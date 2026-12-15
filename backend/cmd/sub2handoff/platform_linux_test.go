//go:build linux

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestControlRecovery(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ctl")
	l, err := listenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	if _, err := listenControl(path); err == nil {
		t.Fatal("replaced live listener")
	}
	l.Close()
	l, err = listenControl(path)
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := os.WriteFile(path, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := listenControl(path); err == nil {
		t.Fatal("overwrote regular file")
	}
	if data, _ := os.ReadFile(path); string(data) != "safe" {
		t.Fatal("file lost")
	}
}

func TestUnreadDisconnect(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.Dial("tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	client.Write([]byte("unread"))
	tcp := peer.(*net.TCPConn)
	if disconnected(tcp) {
		t.Fatal("healthy peer marked closed")
	}
	client.Close()
	end := time.Now().Add(time.Second)
	for !disconnected(tcp) {
		if time.Now().After(end) {
			t.Fatal("missed disconnect")
		}
		time.Sleep(time.Millisecond)
	}
}
