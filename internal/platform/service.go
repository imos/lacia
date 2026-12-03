package platform

import "context"

// Service keeps lacia serve running while the owner is signed in: launchd
// on macOS and Task Scheduler on Windows. What lacia does around it, such
// as asking a busy server to finish first, stays with the caller.
type Service interface {
	// Status reads the registration. A definition of the same name that
	// lacia did not write is reported as Foreign, and left alone.
	Status(ctx context.Context, label string) (ServiceStatus, error)
	// Register writes the definition, which starts the server at the next
	// sign-in. It reports whether the definition changed. While the server
	// runs, an OS that cannot change the definition of a running server
	// leaves it as it is.
	Register(ctx context.Context, def ServiceDef) (changed bool, err error)
	// Start starts the registered server and waits for ready. When ready
	// fails, the server this call started is stopped again.
	Start(ctx context.Context, label string, ready func() error) error
	// Stop ends the running server, and keeps the definition. An OS that
	// cannot end it at once calls drain, which asks the server to end once
	// it is idle, and waits; done is called after the wait, either way.
	Stop(ctx context.Context, label string, drain func() (done func() error, err error)) error
	// Unregister removes the definition of a server that has stopped.
	Unregister(ctx context.Context, label string) error
	// RestartAfterExit tells whether a new server starts by itself when
	// this one ends, as launchd does, so the server may be asked to end
	// once it is idle.
	RestartAfterExit(ctx context.Context, label string) error
}

// ServiceDef is what the OS starts.
type ServiceDef struct {
	Label       string
	Description string // what systemd shows; "" is the server
	Binary      string
	Args        []string
	Env         []string // KEY=VALUE, in order; for an OS that keeps no environment
	Log         string   // where the output goes; "" when the OS cannot send it to a file
	Dir         string   // the working directory; "" leaves it to the OS
}

type ServiceStatus struct {
	Defined bool   // a definition is there, even a disabled one
	Enabled bool   // it starts the server at sign-in
	Running bool   // the server it started is running
	Foreign bool   // someone else wrote a definition of the same name
	Where   string // the definition, for messages
	Path    string // the PATH the definition gives, for lacia doctor
}

// noService is the Service of an OS lacia does not register with.
type noService struct{ os string }

func (n noService) unsupported() error {
	return &Unsupported{OS: n.os, Feature: "ログインのときにサーバーを起動する登録", Instead: "lacia serveでサーバーを起動してください。"}
}

func (n noService) Status(context.Context, string) (ServiceStatus, error) {
	return ServiceStatus{}, n.unsupported()
}

func (n noService) Register(context.Context, ServiceDef) (bool, error) { return false, n.unsupported() }

func (n noService) Start(context.Context, string, func() error) error { return n.unsupported() }

func (n noService) Stop(context.Context, string, func() (func() error, error)) error {
	return n.unsupported()
}

func (n noService) Unregister(context.Context, string) error { return n.unsupported() }

// RestartAfterExit lets lacia restart --when-idle through: the server may
// run under a supervisor lacia does not know of, such as Kubernetes.
func (noService) RestartAfterExit(context.Context, string) error { return nil }
