package schedule

import (
	"errors"
	"time"
)

const ReservedRequestExpiry = 30 * time.Minute

type RequestReservation struct {
	Task    string    `json:"task"`
	Notice  string    `json:"notice"`
	Device  string    `json:"device"`
	Expires time.Time `json:"expires"`
}

func (d *Dispatch) ReserveRequest(id, requestID, value, profile, prompt string, owner OwnerInput, task, notice string, now time.Time) (Execution, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !owner.Active || owner.Text == "" || task == "" || notice == "" || profile == "" {
		return Execution{}, errors.New("対応中の本人確認済みの発言、タスク、調査担当、実行プロファイルを指定してください")
	}
	to, device, err := d.Routing.Route(value)
	if err != nil {
		return Execution{}, err
	}
	if device == LocalDevice {
		return Execution{}, ErrServerDestination
	}
	if e, ok := d.data.Executions[id]; ok {
		if e.Request == requestID && e.To == to.String() && e.Job.Profile == profile && e.Prompt == prompt &&
			e.Reservation != nil && e.Reservation.Task == task && e.Reservation.Notice == notice && e.Reservation.Device == device {
			return e, nil
		}
		return Execution{}, errors.New("このIDは、別の依頼に使われています")
	}
	for _, e := range d.data.Executions {
		if e.Request == requestID {
			return Execution{}, errors.New("この発言の引き継ぎはすでに登録されています")
		}
	}
	e := Execution{ID: id, Request: requestID, OwnerInput: owner.Text, To: to.String(), Kind: to.Kind,
		Prompt: prompt, Status: Reserved, Queued: now, Reservation: &RequestReservation{Task: task, Notice: notice, Device: device, Expires: now.Add(ReservedRequestExpiry)},
		Job: Job{Name: id, Title: "チャットからの依頼", To: to.String(), Profile: profile, Side: true}}
	return e, d.update(func() { d.data.Executions[id] = e })
}

// ReleaseRequest changes the reservation itself into the delivery in one
// durable write. The notice cannot change what the device receives.
func (d *Dispatch) ReleaseRequest(requestID, notice string, now time.Time) (Execution, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, e := range d.data.Executions {
		if e.Request != requestID || e.Reservation == nil || e.Reservation.Notice != notice {
			continue
		}
		if e.Status != Reserved {
			return e, nil
		}
		if _, reason := d.overReserved(e, now); reason != "" {
			if err := d.update(func() { d.skipIfOver(id, e, now) }); err != nil {
				return Execution{}, err
			}
			return Execution{}, errors.New(reason)
		}
		e.Status, e.Device = WaitingConnection, e.Reservation.Device
		return e, d.update(func() { d.data.Executions[id] = e })
	}
	return Execution{}, errors.New("この終了通知に対応する引き継ぎの予約がありません")
}

// CancelRequest may still stop a dispatched execution until a device acquires
// its start claim. No second device can replace an execution that has begun.
func (d *Dispatch) CancelRequest(id, task string, now time.Time) (Execution, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.data.Executions[id]
	if !ok || e.Reservation == nil || e.Reservation.Task != task {
		return Execution{}, errors.New("このタスクの引き継ぎの予約が見つかりません")
	}
	if !e.Started.IsZero() {
		return Execution{}, errors.New("端末がすでに実行を始めています。どこまで済んだかを確認してください")
	}
	if e.Result.Settled {
		return e, nil
	}
	e.Status = Skipped
	e.Result = Result{Settled: true, Finished: now, Error: "引き継ぎの予約が取り消されました。"}
	return e, d.update(func() { d.data.Executions[id] = e })
}

func (d *Dispatch) overReserved(e Execution, now time.Time) (string, string) {
	if !now.Before(e.Reservation.Expires) {
		return Missed, "引き継ぎの予約から30分たったため、見送りました。"
	}
	if d.HandoffTaskOpen == nil || !d.HandoffTaskOpen(e.Reservation.Task) {
		return Skipped, "対象のタスクを続けられないため、引き継ぎを見送りました。"
	}
	to, device, err := d.Routing.Route(e.To)
	if err != nil || to.String() != e.To || device != e.Reservation.Device {
		return Skipped, "登録した端末の宛先が変わったため、引き継ぎを見送りました。"
	}
	return "", ""
}
