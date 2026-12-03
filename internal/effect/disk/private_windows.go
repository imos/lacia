package disk

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Private reports, as nil, that what path names belongs to the user lacia
// runs as. Windows keeps who may read a file in its access list, not in the
// permission bits, which Go reads as 0666 for every ordinary file; the
// owner is what the owner's files have in common. A process an
// administrator runs elevated may give its files to the Administrators
// group, so that owner counts too. A symbolic link is followed.
func Private(path string) error {
	if _, err := os.Stat(path); err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return &os.PathError{Op: "private", Path: path, Err: err}
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return &os.PathError{Op: "private", Path: path, Err: err}
	}
	token := windows.GetCurrentProcessToken()
	if user, err := token.GetTokenUser(); err == nil && owner.Equals(user.User.Sid) {
		return nil
	}
	if given, err := defaultOwner(token); err == nil && owner.Equals(given) {
		return nil
	}
	return &os.PathError{Op: "private", Path: path, Err: errNotPrivate}
}

// defaultOwner is the owner the token gives the files it creates. The SID
// is copied out of the buffer: the compiler may keep a small buffer on the
// stack, as it cannot see the pointer read from it.
func defaultOwner(token windows.Token) (*windows.SID, error) {
	var size uint32
	windows.GetTokenInformation(token, windows.TokenOwner, nil, 0, &size)
	if size < uint32(unsafe.Sizeof(uintptr(0))) {
		return nil, windows.ERROR_INSUFFICIENT_BUFFER
	}
	buffer := make([]byte, size)
	if err := windows.GetTokenInformation(token, windows.TokenOwner, &buffer[0], size, &size); err != nil {
		return nil, err
	}
	return (*struct{ Owner *windows.SID })(unsafe.Pointer(&buffer[0])).Owner.Copy()
}
