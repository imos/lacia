package orgpack

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/imos/lacia-system/internal/effect/disk"
)

const (
	StateFile     = ".lacia/organization-pack.json"
	RoutineID     = "S0005"
	maxStoreBytes = 16 << 20
)

var ErrPackChanged = errors.New("組織パックが先に更新されました。現在のコミットを確かめてください")

type State struct {
	Area          string
	Auto          bool
	DestinationID int64
	Current       *Snapshot
	Previous      *Snapshot
}

type storedSnapshot struct {
	Snapshot  *Snapshot `json:"snapshot"`
	SHA256    string    `json:"sha256"`
	AppliedAt time.Time `json:"applied_at"`
}

type storedState struct {
	Schema        int             `json:"schema"`
	Area          string          `json:"area"`
	Auto          bool            `json:"auto"`
	DestinationID int64           `json:"destination_id"`
	Current       *storedSnapshot `json:"current"`
	Previous      *storedSnapshot `json:"previous,omitempty"`
}

// legacyLock is where versions before 2026-12 kept the lock, inside the
// records. Records on a directory shared from a Mac into Docker Desktop do
// not keep flock, so the lock moved to the state of the machine.
const legacyLock = "local/organization-pack.lock"

type Store struct {
	records *disk.Dir
	locks   *disk.Dir
}

// NewStore reads and changes the record of the pack. Changes take a lock in
// locks, the state directory that the server and the commands on the
// machine share (LACIA_HOME/state). A store that only loads may pass nil.
func NewStore(records, locks *disk.Dir) Store {
	return Store{records, locks}
}

// LockName is the lock of the records in the state directory. It is named
// after the records, so that two records on one machine do not wait on
// each other.
func LockName(records string) string {
	path, err := filepath.Abs(records)
	if err == nil {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
	} else {
		path = records
	}
	sum := sha256.Sum256([]byte(filepath.Clean(path)))
	return fmt.Sprintf("locks/organization-pack-%x.lock", sum[:8])
}

func (s Store) Load() (State, error) {
	data, err := s.read()
	if err != nil {
		return State{}, err
	}
	return data.state()
}

func (s Store) read() (storedState, error) {
	var state storedState
	info, err := s.records.Lstat(StateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStoreBytes {
		return state, errors.New("組織パックの記録は通常の大きさのファイルに保存してください")
	}
	file, err := s.records.Open(StateFile)
	if err != nil {
		return state, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxStoreBytes+1))
	if err != nil || len(data) > maxStoreBytes {
		return state, errors.New("組織パックの記録を読み切れません")
	}
	if err := decodeStrict(data, &state); err != nil {
		return state, fmt.Errorf("組織パックの記録を読めません。%w", err)
	}
	if state.Schema != 1 || !validArea(state.Area) || state.DestinationID <= 0 || state.Current == nil {
		return state, errors.New("組織パックの記録の形式を確かめてください")
	}
	return state, nil
}

func validArea(area string) bool {
	return len(area) <= 100 && namePattern.MatchString(area) && area != "system"
}

func (d storedState) state() (State, error) {
	state := State{Area: d.Area, Auto: d.Auto, DestinationID: d.DestinationID}
	if d.Schema == 0 {
		return state, nil
	}
	if err := d.Current.verify(); err != nil {
		return State{}, err
	}
	state.Current = d.Current.Snapshot
	if d.Previous != nil {
		if err := d.Previous.verify(); err != nil {
			return State{}, err
		}
		state.Previous = d.Previous.Snapshot
	}
	return state, nil
}

func (d storedSnapshot) verify() error {
	if err := d.Snapshot.validate(); err != nil {
		return err
	}
	if d.AppliedAt.IsZero() || d.SHA256 != snapshotDigest(d.Snapshot) {
		return fmt.Errorf("記録にある組織パックの写しがコミット %s の保存内容と一致しません", d.Snapshot.Commit)
	}
	return nil
}

func snapshotDigest(snapshot *Snapshot) string {
	bytes, _ := json.Marshal(snapshot)
	return fmt.Sprintf("%x", sha256.Sum256(bytes))
}

type ApplyOptions struct {
	Area          string
	ExpectedBase  string
	DestinationID int64
	Automatic     bool
	FastForward   bool
}

func (s Store) Apply(next *Snapshot, opts ApplyOptions) (State, error) {
	if err := next.validate(); err != nil {
		return State{}, err
	}
	if !validArea(opts.Area) || opts.DestinationID <= 0 {
		return State{}, errors.New("組織パックを使う領域と記録リポジトリーを確かめてください")
	}
	return s.change(func(data *storedState) error {
		current, err := data.state()
		if err != nil {
			return err
		}
		if current.Current == nil {
			if opts.Automatic || opts.ExpectedBase != "" {
				return ErrPackChanged
			}
			data.Schema, data.Area, data.DestinationID = 1, opts.Area, opts.DestinationID
		} else {
			if current.Current.Commit != opts.ExpectedBase || current.Area != opts.Area || current.DestinationID != opts.DestinationID {
				return ErrPackChanged
			}
			if !SameRepository(current.Current, next) {
				return errors.New("組織パックの取得元または公開範囲が変わりました")
			}
			if current.Current.Commit == next.Commit {
				if data.Current.SHA256 != snapshotDigest(next) {
					return errors.New("同じコミットの組織パックの内容が変わりました")
				}
				return nil
			}
			if opts.Automatic && !CanAutoApply(current, next, opts.FastForward) {
				return errors.New("この組織パックの変更には、取り込む前に確認が要ります")
			}
		}
		data.Previous = data.Current
		data.Current = &storedSnapshot{next, snapshotDigest(next), time.Now().UTC()}
		return nil
	})
}

func CanAutoApply(current State, next *Snapshot, fastForward bool) bool {
	base := current.Current
	return current.Auto && fastForward && base != nil && next != nil && base.Commit != next.Commit &&
		SameRepository(base, next) &&
		base.Manifest == next.Manifest
}

func (s Store) SetAuto(enabled bool) (State, error) {
	return s.change(func(data *storedState) error {
		if data.Current == nil {
			return errors.New("組織パックが登録されていません")
		}
		data.Auto = enabled
		return nil
	})
}

// Rollback needs only the local copy and leaves automatic updates paused.
func (s Store) Rollback() (State, error) {
	return s.change(func(data *storedState) error {
		if data.Previous == nil {
			return errors.New("元に戻せる組織パックの写しがありません")
		}
		if err := data.Previous.verify(); err != nil {
			return err
		}
		data.Current, data.Previous = data.Previous, data.Current
		if err := data.Previous.verify(); err != nil {
			data.Previous = nil
		}
		data.Auto = false
		return nil
	})
}

func (s Store) change(apply func(*storedState) error) (State, error) {
	if s.locks == nil {
		return State{}, errors.New("組織パックの記録を守るロックの置き場所がありません")
	}
	lock, err := s.locks.OpenLock(LockName(s.records.Path()), 0o600)
	if err != nil {
		return State{}, err
	}
	defer lock.Close()
	if err := disk.LockFile(lock, true); err != nil {
		return State{}, err
	}
	defer disk.UnlockFile(lock)
	defer s.lockLegacy()()
	data, err := s.read()
	if err != nil {
		return State{}, err
	}
	if err := apply(&data); err != nil {
		return State{}, err
	}
	state, err := data.state()
	if err != nil {
		return State{}, err
	}
	contents, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return State{}, err
	}
	if err := s.records.WriteFile(StateFile, append(contents, '\n'), 0o644); err != nil {
		return State{}, err
	}
	return state, nil
}

// lockLegacy also takes the lock that older versions take in the records,
// when one is there, so that a command of the old version still waits
// while the binary is being replaced. A new install makes no such file.
// The lock is taken after the new one, in the order that every version
// keeps, and a failure to take it is ignored: it guards nothing that the
// new lock does not, and a directory shared from a Mac may refuse it.
func (s Store) lockLegacy() func() {
	info, err := s.records.Lstat(legacyLock)
	if err != nil || !info.Mode().IsRegular() {
		return func() {}
	}
	lock, err := s.records.OpenLock(legacyLock, 0o600)
	if err != nil {
		return func() {}
	}
	if disk.LockFile(lock, true) != nil {
		lock.Close()
		return func() {}
	}
	return func() { disk.UnlockFile(lock); lock.Close() }
}

func ChangedFiles(current, candidate *Snapshot) []string {
	if candidate == nil {
		return nil
	}
	changed := make(map[string]bool)
	if current == nil || current.Manifest != candidate.Manifest {
		changed[manifestPath] = true
	}
	for name, contents := range candidate.Files {
		var before string
		var existed bool
		if current != nil {
			before, existed = current.Files[name]
		}
		if !existed || before != contents {
			changed[name] = true
		}
	}
	if current != nil {
		for name := range current.Files {
			if _, found := candidate.Files[name]; !found {
				changed[name] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(changed))
}
