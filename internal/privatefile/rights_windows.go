package privatefile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// rights are who can access something.
type rights struct {
	missing bool // the disk knows none, so everybody has access
	foreign bool // it belongs to another user, who can always change the rights
	wide    bool // other users have some access
	own     bool // the rights are its own instead of those of the directory above
}

func (r rights) private() bool { return !r.missing && !r.foreign && !r.wide }

func currentUser() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

// trusted also accepts who can read everything anyway.
func trusted(sid, user *windows.SID) bool {
	return sid.Equals(user) || sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		// These two stand for the owner, who was checked.
		sid.IsWellKnown(windows.WinCreatorOwnerSid) || sid.IsWellKnown(windows.WinCreatorOwnerRightsSid)
}

func look(f *os.File, user *windows.SID) (rights, error) {
	var features uint32
	if err := windows.GetVolumeInformationByHandle(windows.Handle(f.Fd()), nil, 0, nil, nil, &features, nil, 0); err != nil {
		return rights{}, fmt.Errorf("disk of %s: %w", f.Name(), err)
	}
	if features&windows.FILE_PERSISTENT_ACLS == 0 {
		return rights{missing: true}, nil
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return rights{}, fmt.Errorf("access rights of %s: %w", f.Name(), err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return rights{}, err
	}
	owner, _, err := sd.Owner()
	r := rights{own: control&windows.SE_DACL_PROTECTED != 0, foreign: err != nil || owner == nil || !trusted(owner, user)}
	list, _, err := sd.DACL()
	if err != nil || list == nil { // without a list, everybody has access
		r.wide = true
		return r, nil
	}
	for i := range uint32(list.AceCount) {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(list, i, &entry); err != nil {
			return rights{}, err
		}
		switch entry.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			if entry.Mask != 0 && !trusted((*windows.SID)(unsafe.Pointer(&entry.SidStart)), user) {
				r.wide = true
			}
		default: // conditions and other kinds that nobody needs here
			r.wide = true
		}
	}
	return r, nil
}

func lookAt(path string, user *windows.SID) (rights, error) {
	f, err := os.Open(path)
	if err != nil {
		return rights{}, err
	}
	r, err := look(f, user)
	return r, errors.Join(err, f.Close())
}

func check(f *os.File) error {
	user, err := currentUser()
	if err != nil {
		return err
	}
	r, err := look(f, user)
	switch {
	case err != nil:
		return err
	case r.missing:
		return withoutRights(f.Name())
	case r.foreign:
		return belongsToOther(f.Name())
	case r.wide:
		return fmt.Errorf("%s: %w; restrict it with these two commands: icacls \"%[1]s\" /reset and icacls \"%[1]s\" /inheritance:r /grant:r \"*%[3]s:F\"",
			f.Name(), ErrNotPrivate, user)
	}
	return nil
}

func withoutRights(path string) error {
	return fmt.Errorf("%s: %w, because its disk has no access rights; use a disk formatted with NTFS, best a place in your user profile", path, ErrNotPrivate)
}

func belongsToOther(path string) error {
	return fmt.Errorf("%s: %w, because it belongs to another user; if it is yours, take it over with: takeown /F \"%[1]s\"", path, ErrNotPrivate)
}

// list describes access for the user and those who can read everything anyway,
// like in a user profile. Without the administrators, nobody could open a
// backup after Windows was installed again.
func list(user *windows.SID, isDirectory bool) (*windows.SECURITY_DESCRIPTOR, error) {
	inherit := ""
	if isDirectory {
		inherit = "OICI" // files and directories in it get the same
	}
	return windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;%[1]s;FA;;;%[2]s)(A;%[1]s;FA;;;SY)(A;%[1]s;FA;;;BA)", inherit, user))
}

// remote reports whether a directory is on another computer. That one decides
// about access and may not know the user, who could then lose it.
func remote(path string) bool {
	from, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	volume := make([]uint16, windows.MAX_LONG_PATH)
	return windows.GetVolumePathName(from, &volume[0], uint32(len(volume))) == nil && windows.GetDriveType(&volume[0]) == windows.DRIVE_REMOTE
}

func create(path string) (*os.File, error) {
	if remote(filepath.Dir(path)) {
		return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	}
	user, err := currentUser()
	if err != nil {
		return nil, err
	}
	sd, err := list(user, false)
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Disks without access rights ignore the list.
	attributes := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, attributes,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

func directory(path string) error {
	if remote(path) {
		return nil
	}
	user, err := currentUser()
	if err != nil {
		return err
	}
	r, err := lookAt(path, user)
	switch {
	case err != nil:
		return err
	case r.missing:
		return withoutRights(path)
	case r.foreign:
		return belongsToOther(path)
	case r.wide && r.own:
		return fmt.Errorf("%s: %w; to restrict it again, run this command and then start the program again: icacls \"%[1]s\" /reset", path, ErrNotPrivate)
	case !r.own:
		if err := restrict(path, user, true); err != nil {
			return err
		}
	}
	// Whoever knows the path of a file can open it without access to the
	// directory, so each one counts.
	return filepath.WalkDir(path, func(name string, e fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // another process works here, which the lock will tell
			return nil
		}
		if err != nil || name == path || !e.IsDir() && !e.Type().IsRegular() {
			return err
		}
		r, err := lookAt(name, user)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || r.private() {
			return err
		}
		if r.foreign {
			return belongsToOther(name)
		}
		return restrict(name, user, e.IsDir())
	})
}

// restrict gives a file or directory its own access rights. It fails only if
// others still have access afterwards.
func restrict(path string, user *windows.SID, isDirectory bool) error {
	failed := set(path, user, isDirectory)
	r, err := lookAt(path, user)
	if err != nil || r.private() {
		return err
	}
	return errors.Join(fmt.Errorf("%s: %w, and the program cannot change that; use a place in your user profile", path, ErrNotPrivate), failed)
}

func set(path string, user *windows.SID, isDirectory bool) error {
	sd, err := list(user, isDirectory)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.READ_CONTROL|windows.WRITE_DAC, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	return errors.Join(windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil), windows.CloseHandle(h))
}
