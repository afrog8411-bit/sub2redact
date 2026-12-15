//go:build !linux

package main

import "net"

// Other platforms rely on net/http request cancellation.
func disconnected(*net.TCPConn) bool { return false }

func listenControl(path string) (net.Listener, error) {
	return net.Listen("unix", path)
}
