//go:build linux

package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// net/http may not notice a disconnect while a POST body is unread.
// Check for a hangup before releasing the queued request without consuming
// any buffered bytes, even when a full body arrived before the FIN.
func disconnected(c *net.TCPConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return true
	}
	ep, err := syscall.EpollCreate1(syscall.EPOLL_CLOEXEC)
	if err != nil {
		return true
	}
	defer syscall.Close(ep)
	closed := true
	err = raw.Control(func(fd uintptr) {
		event := syscall.EpollEvent{Events: syscall.EPOLLRDHUP}
		if syscall.EpollCtl(ep, syscall.EPOLL_CTL_ADD, int(fd), &event) != nil {
			return
		}
		var events [1]syscall.EpollEvent
		n, e := syscall.EpollWait(ep, events[:], 0)
		closed = e != nil || n != 0
	})
	return err != nil || closed
}

func owned(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid())
}

// Only reclaim a stale stream socket in a caller-owned private directory.
// Serialize recovery attempts and never unlink a live socket or a symlink.
func listenControl(path string) (net.Listener, error) {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err = syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if !errors.Is(err, syscall.EADDRINUSE) {
		return l, err
	}
	info, e := dir.Stat()
	if e != nil || !owned(info) || info.Mode().Perm()&0077 != 0 {
		return nil, err
	}
	old, e := os.Lstat(path)
	if e != nil || old.Mode()&os.ModeSocket == 0 || !owned(old) {
		return nil, err
	}
	c, e := net.DialTimeout("unix", path, time.Second)
	if e == nil {
		c.Close()
		return nil, err
	}
	if !errors.Is(e, syscall.ECONNREFUSED) {
		return nil, err
	}
	now, e := os.Lstat(path)
	if e != nil || !os.SameFile(old, now) {
		return nil, err
	}
	if e = os.Remove(path); e != nil {
		return nil, e
	}
	return net.Listen("unix", path)
}
