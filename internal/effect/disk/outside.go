package disk

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// These are the only places lacia writes outside the records and the tools
// directory:
//
//   - the definition that keeps the server running (a launchd agent, or a
//     systemd unit of the user), and the links that put lacia, and the gh
//     lacia setup installed, in PATH, each at a path fixed here;
//   - a directory in the system's temporary directory for what lasts one
//     conversation (TempDir), or for the socket of a Codex whose state
//     directory belongs to another user (SocketDir);
//   - the homes and work directories of the logins that the owner names in
//     the settings (MakeLoginDir and the two after it);
//   - the directory of the menu-bar app, where lacia agent keeps its state
//     (OpenNotifierState);
//   - the directory the owner names for lacia shims (OpenShimsDir);
//   - the directory of the socket that lacia agents listens on, named by
//     LACIA_AGENTS_SOCKET (PrepareAgentsSocket).

// InstallLaunchAgent writes ~/Library/LaunchAgents/<label>.plist.
func InstallLaunchAgent(label string, plist []byte) error {
	dir, name, err := launchAgent(label)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.WriteFile(name, plist, 0o644)
}

func RemoveLaunchAgent(label string) error {
	dir, name, err := launchAgent(label)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Remove(name)
}

func launchAgent(label string) (*Dir, string, error) {
	if err := checkLabel(label); err != nil {
		return nil, "", err
	}
	dir, err := homeDir("Library/LaunchAgents", 0o755)
	return dir, label + ".plist", err
}

func checkLabel(label string) error {
	if label == "" || strings.ContainsAny(label, `/\`) || strings.HasPrefix(label, ".") {
		return fmt.Errorf("常駐の名前%qは、ファイルの名前に使えません", label)
	}
	return nil
}

// SystemdUnitPath is where systemd looks for the units of the user:
// $XDG_CONFIG_HOME/systemd/user, or ~/.config/systemd/user.
func SystemdUnitPath(label string) (string, error) {
	if err := checkLabel(label); err != nil {
		return "", err
	}
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		config = filepath.Join(home, ".config")
	}
	return filepath.Join(config, "systemd", "user", label+".service"), nil
}

// InstallSystemdUnit writes the unit of the user at SystemdUnitPath.
func InstallSystemdUnit(label string, unit []byte) error {
	path, err := SystemdUnitPath(label)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	dir, err := open(filepath.Dir(path), 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.WriteFile(filepath.Base(path), unit, 0o644)
}

func RemoveSystemdUnit(label string) error {
	path, err := SystemdUnitPath(label)
	if err != nil {
		return err
	}
	dir, err := open(filepath.Dir(path), 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Remove(filepath.Base(path))
}

// LinkCommand makes ~/.local/bin/<name> a symbolic link to target,
// replacing what was there in one step. The names are the commands lacia
// setup puts there: lacia, and gh when it installed gh.
func LinkCommand(name, target string) error {
	if name != filepath.Base(name) {
		return fmt.Errorf("%sは、~/.local/binに置くコマンドの名前ではありません", name)
	}
	dir, err := homeDir(".local/bin", 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	tmp := ".lacia.tmp-" + rand.Text()
	err = dir.root.Symlink(target, tmp)
	if err == nil {
		err = dir.root.Rename(tmp, name)
	}
	if err != nil {
		dir.root.Remove(tmp)
	}
	return dir.fail("link", name, err)
}

// UnlinkCommand removes ~/.local/bin/<name> only when it is a link: a file
// there was put by someone else.
func UnlinkCommand(name string) error {
	if name != filepath.Base(name) {
		return fmt.Errorf("%sは、~/.local/binに置くコマンドの名前ではありません", name)
	}
	dir, err := homeDir(".local/bin", 0o755)
	if err != nil {
		return err
	}
	defer dir.Close()
	info, err := dir.root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) || err == nil && info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	return dir.Remove(name)
}

func homeDir(name string, mode os.FileMode) (*Dir, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, name)
	if err := os.MkdirAll(path, mode); err != nil {
		return nil, err
	}
	return open(path, mode)
}

// TempDir makes a new directory in the system's temporary directory, for
// what lasts one conversation; only the owner may read it.
func TempDir(prefix string) (string, error) { return os.MkdirTemp("", prefix+"*") }

// OpenTempDir opens a directory that TempDir made, by its name.
func OpenTempDir(name string) (*Dir, error) {
	if name != filepath.Base(name) || name == "." || name == ".." {
		return nil, fmt.Errorf("%sは一時ディレクトリーの中の名前ではありません", name)
	}
	return open(filepath.Join(os.TempDir(), name), 0o700)
}

// RemoveTempDir removes a directory that TempDir made, and nothing else.
func RemoveTempDir(path string) error {
	if filepath.Dir(path) != filepath.Clean(os.TempDir()) {
		return fmt.Errorf("%sは一時ディレクトリーの中にないので、消しません", path)
	}
	return os.RemoveAll(path)
}

// SocketDir opens the directory of that name in the system's temporary
// directory, making it when missing. The name stays the same across
// restarts, so that a server finds the program it left running.
func SocketDir(name string) (*Dir, error) {
	if name != filepath.Base(name) {
		return nil, fmt.Errorf("%sは一時ディレクトリーの中の名前ではありません", name)
	}
	path := filepath.Join(os.TempDir(), name)
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	return open(path, 0o700)
}

// PrepareAgentsSocket makes the directory of the socket at path, which only
// the owner may enter, and removes a socket an earlier lacia agents left
// there. The directory keeps out other users, so it must not be one that
// others may enter: /tmp itself is refused.
func PrepareAgentsSocket(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("%sは、ほかの利用者も入れるディレクトリーです。持ち主だけが入れるディレクトリーの中にソケットを置いてください", dir)
	}
	if info, err := os.Lstat(path); err == nil && info.Mode().Type() == os.ModeSocket {
		return os.Remove(path)
	}
	return nil
}

// OpenNotifierState opens the directory the menu-bar app gives lacia agent
// for its state, making it when missing; only the owner may read it.
func OpenNotifierState(path string) (*Dir, error) {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return nil, err
	}
	return open(path, 0o700)
}

// OpenShimsDir opens the directory the owner names for the commands that
// lacia shims writes, making it when missing.
func OpenShimsDir(path string) (*Dir, error) {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, err
	}
	return open(path, 0o755)
}

// MakeLoginDir makes the directory at path, with missing parents, for a
// login the owner named. A directory already there is left as it is.
func MakeLoginDir(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// WriteLoginConfig writes the settings of a login the owner named, which
// must not exist yet.
func WriteLoginConfig(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	d, err := open(filepath.Dir(path), 0o700)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.CreateNew(filepath.Base(path), data, 0o600)
}

// OpenLoginList opens the directory of the list of logins (logins.json),
// which the owner may have placed outside ~/.lacia with LACIA_CONFIG_DIR,
// making it when missing.
func OpenLoginList(path string) (*Dir, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return open(filepath.Dir(path), 0o700)
}

// LinkLoginGit makes path, in the home of a login the owner named, a
// symbolic link to target. It does not replace what is already at path.
func LinkLoginGit(target, path string) error {
	d, err := open(filepath.Dir(path), 0o700)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.fail("link", filepath.Base(path), d.root.Symlink(target, filepath.Base(path)))
}

// OpenWorkKubeConfig opens the existing, standard Mac kubeconfig directory.
// The caller uses the regular file config and cooperates with its config.lock.
func OpenWorkKubeConfig() (*Dir, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".kube")
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("MacのKubernetes設定ディレクトリーを開けませんでした")
	}
	return open(path, 0o700)
}
