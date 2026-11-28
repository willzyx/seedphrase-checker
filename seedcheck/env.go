package main

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"syscall"
)

// checkEnvironment inspects the running system from PID 1 and returns
// human-readable facts plus a list of anything that contradicts the design:
// no network stack, no block layer, nothing in the initramfs but this binary.
func checkEnvironment() (info, problems []string) {
	// 1. initramfs contents, before we create anything ourselves.
	root, dev := listDir("/"), listDir("/dev")
	if strings.Join(root, " ") == "dev init" && strings.Join(dev, " ") == "console" {
		info = append(info, "Initramfs       clean: only /init and /dev/console")
	} else {
		problems = append(problems, fmt.Sprintf(
			"unexpected files (boot loader injected an initrd?): / = %v, /dev = %v", root, dev))
	}

	// 2. kernel identity.
	var u syscall.Utsname
	if syscall.Uname(&u) == nil {
		info = append(info, fmt.Sprintf("Kernel          %s %s", cstr(u.Sysname[:]), cstr(u.Release[:])))
	}

	// 3. no network stack: socket() itself must not exist.
	families := []struct {
		name string
		af   int
	}{{"inet", syscall.AF_INET}, {"inet6", syscall.AF_INET6}, {"unix", syscall.AF_UNIX},
		{"netlink", syscall.AF_NETLINK}, {"packet", syscall.AF_PACKET}}
	netOK := true
	for _, f := range families {
		fd, err := syscall.Socket(f.af, syscall.SOCK_DGRAM, 0)
		if err == nil {
			syscall.Close(fd)
		}
		if err != syscall.ENOSYS {
			netOK = false
			problems = append(problems, fmt.Sprintf("socket(%s) did not fail with ENOSYS (got: %v)", f.name, err))
		}
	}
	if netOK {
		info = append(info, "Network         none: kernel has no socket() system call")
	}

	// 4. no block layer and no network devices, as seen through sysfs.
	if err := os.Mkdir("/sys", 0o555); err != nil {
		problems = append(problems, "cannot create /sys: "+err.Error())
		return
	}
	defer os.Remove("/sys")
	const flags = syscall.MS_RDONLY | syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC
	if err := syscall.Mount("sysfs", "/sys", "sysfs", flags, ""); err != nil {
		problems = append(problems, "cannot mount sysfs to inspect devices: "+err.Error())
		return
	}
	defer syscall.Unmount("/sys", 0)
	storageOK := true
	for _, p := range []string{"/sys/block", "/sys/class/block", "/sys/class/net", "/sys/class/scsi_host", "/sys/class/mmc_host"} {
		if _, err := os.Stat(p); err == nil {
			storageOK = false
			problems = append(problems, p+" exists: kernel has storage or network support")
		}
	}
	if storageOK {
		info = append(info, "Storage         none: kernel has no block layer, nothing can be written to disk")
	}
	return
}

func listDir(path string) []string {
	ents, err := os.ReadDir(path)
	if err != nil {
		return []string{"<" + err.Error() + ">"}
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func cstr(b []int8) string {
	var sb strings.Builder
	for _, c := range b {
		if c == 0 {
			break
		}
		sb.WriteByte(byte(c))
	}
	return sb.String()
}
