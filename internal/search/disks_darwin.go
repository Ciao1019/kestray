package search

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

const (
	mntSnapshot  = 0x40000000 // MNT_SNAPSHOT in <sys/mount.h>
	cfUTF8       = 0x08000100 // kCFStringEncodingUTF8
	daFramework  = "/System/Library/Frameworks/DiskArbitration.framework/DiskArbitration"
	cfFramework  = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
)

var (
	daOnce   sync.Once
	daLoaded bool

	daSessionCreate       func(alloc uintptr) uintptr
	daDiskCreateFromBSD   func(alloc, session uintptr, name *byte) uintptr
	daDiskCreateFromVol   func(alloc, session, url uintptr) uintptr
	daDiskCopyDescription func(disk uintptr) uintptr

	daCFRelease         func(ref uintptr)
	daCFGetTypeID       func(ref uintptr) uintptr
	daCFStringGetTypeID func() uintptr
	daCFStringGetCStr   func(str uintptr, buf *byte, max int, enc uint32) bool
	daCFDictGetValue    func(dict, key uintptr) uintptr
	daCFURLCreateFromFS func(alloc uintptr, buf *byte, n int, isDir bool) uintptr

	daKeyModel      uintptr
	daKeyProtocol   uintptr
	daKeyDevicePath uintptr
)

func loadDiskArbitration() bool {
	daOnce.Do(func() {
		da, err := purego.Dlopen(daFramework, purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		cf, err := purego.Dlopen(cfFramework, purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		sym := func(lib uintptr, name string) (uintptr, bool) {
			addr, err := purego.Dlsym(lib, name)
			if err != nil || addr == 0 {
				return 0, false
			}
			p := *(*unsafe.Pointer)(unsafe.Pointer(&addr))
			return *(*uintptr)(p), true
		}
		var ok1, ok2, ok3 bool
		daKeyModel, ok1 = sym(da, "kDADiskDescriptionDeviceModelKey")
		daKeyProtocol, ok2 = sym(da, "kDADiskDescriptionDeviceProtocolKey")
		daKeyDevicePath, ok3 = sym(da, "kDADiskDescriptionDevicePathKey")
		if !ok1 || !ok2 || !ok3 {
			return
		}
		purego.RegisterLibFunc(&daSessionCreate, da, "DASessionCreate")
		purego.RegisterLibFunc(&daDiskCreateFromBSD, da, "DADiskCreateFromBSDName")
		purego.RegisterLibFunc(&daDiskCreateFromVol, da, "DADiskCreateFromVolumePath")
		purego.RegisterLibFunc(&daDiskCopyDescription, da, "DADiskCopyDescription")
		purego.RegisterLibFunc(&daCFRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&daCFGetTypeID, cf, "CFGetTypeID")
		purego.RegisterLibFunc(&daCFStringGetTypeID, cf, "CFStringGetTypeID")
		purego.RegisterLibFunc(&daCFStringGetCStr, cf, "CFStringGetCString")
		purego.RegisterLibFunc(&daCFDictGetValue, cf, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&daCFURLCreateFromFS, cf, "CFURLCreateFromFileSystemRepresentation")
		daLoaded = true
	})
	return daLoaded
}

func daDictString(dict, key, strTypeID uintptr) string {
	val := daCFDictGetValue(dict, key)
	if val == 0 || daCFGetTypeID(val) != strTypeID {
		return ""
	}
	var buf [1024]byte
	if !daCFStringGetCStr(val, &buf[0], len(buf), cfUTF8) {
		return ""
	}
	return unix.ByteSliceToString(buf[:])
}

func isDiskImage(session uintptr, mntFrom, mountPath string) bool {
	if session == 0 {
		return false
	}
	var disk uintptr
	if strings.HasPrefix(mntFrom, "/dev/") {
		cstr := append([]byte(mntFrom), 0)
		disk = daDiskCreateFromBSD(0, session, &cstr[0])
		runtime.KeepAlive(cstr)
	}
	if disk == 0 && mountPath != "" {
		raw := []byte(mountPath)
		if len(raw) > 0 {
			url := daCFURLCreateFromFS(0, &raw[0], len(raw), true)
			runtime.KeepAlive(raw)
			if url != 0 {
				disk = daDiskCreateFromVol(0, session, url)
				daCFRelease(url)
			}
		}
	}
	if disk == 0 {
		return false
	}
	defer daCFRelease(disk)
	desc := daDiskCopyDescription(disk)
	if desc == 0 {
		return false
	}
	defer daCFRelease(desc)
	strType := daCFStringGetTypeID()
	if strings.EqualFold(daDictString(desc, daKeyModel, strType), "Disk Image") {
		return true
	}
	if strings.EqualFold(daDictString(desc, daKeyProtocol, strType), "Disk Image") {
		return true
	}
	devPath := daDictString(desc, daKeyDevicePath, strType)
	return strings.Contains(devPath, "DiskImage") || strings.Contains(devPath, "IOHDIX")
}

func skipVolumeStatfs(flags uint32, fstype string) bool {
	if flags&unix.MNT_LOCAL == 0 || flags&unix.MNT_DONTBROWSE != 0 || flags&mntSnapshot != 0 {
		return true
	}
	switch fstype {
	case "cd9660", "udf", "cddafs", "devfs", "autofs", "nullfs":
		return true
	}
	return false
}

// LocalRoots treats the merged macOS system/data tree as one volume. Other
// APFS mounts (Preboot, VM, snapshots, etc.) and transient disk images (.dmg)
// aren't indexed as local disks.
func LocalRoots() ([]string, error) {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	mounts := make([]unix.Statfs_t, n+8)
	n, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT)
	if err != nil {
		return nil, err
	}
	var session uintptr
	defer func() {
		if session != 0 {
			daCFRelease(session)
		}
	}()
	roots := []string{"/"}
	for i := range min(n, len(mounts)) {
		m := &mounts[i]
		path := unix.ByteSliceToString(m.Mntonname[:])
		if filepath.Dir(path) != "/Volumes" {
			continue
		}
		fstype := unix.ByteSliceToString(m.Fstypename[:])
		if skipVolumeStatfs(m.Flags, fstype) {
			continue
		}
		if session == 0 && loadDiskArbitration() {
			session = daSessionCreate(0)
		}
		from := unix.ByteSliceToString(m.Mntfromname[:])
		if isDiskImage(session, from, path) {
			continue
		}
		roots = append(roots, path)
	}
	slices.Sort(roots)
	return slices.Compact(roots), nil
}

func skipMount(path string) bool {
	switch path {
	case "/dev", "/net", "/Network", "/Volumes", "/System/Volumes", "/home", "/cores":
		return true
	}
	return false
}
