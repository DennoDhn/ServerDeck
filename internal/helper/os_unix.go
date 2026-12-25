package helper

import (
	"net"
	"os"
	"syscall"
)

func openLog(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

func ownerUID(st os.FileInfo) int {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return int(s.Uid)
	}
	return -1
}

func peerUID(c *net.UnixConn) (uid int, err error) {
	rc, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid = -1
	if e := rc.Control(func(fd uintptr) { uid, err = peerCred(int(fd)) }); e != nil {
		return -1, e
	}
	return uid, err
}
