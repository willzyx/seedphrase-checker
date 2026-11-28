package main

import (
	"io"
	"syscall"
	"time"
	"unsafe"
)

// key is one of the five keys the tool reacts to.
type key int

const (
	keyNone key = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyQuit // dev mode only: end of input or Ctrl+C
)

// keyParser turns console bytes into keys. Only the four arrows and Enter
// exist; every other byte, including the rest of longer escape sequences, is
// dropped without any effect.
type keyParser struct{ state int }

const (
	psText = iota
	psEsc  // after ESC
	psCSI  // after ESC [ : parameter bytes, then one final byte
	psSS3  // after ESC O : one final byte
)

func (p *keyParser) feed(b byte) key {
	switch p.state {
	case psEsc:
		switch b {
		case '[':
			p.state = psCSI
		case 'O':
			p.state = psSS3
		case 0x1b:
		case '\r', '\n':
			p.state = psText
			return keyEnter
		default:
			p.state = psText
		}
		return keyNone
	case psCSI:
		if b >= 0x40 && b <= 0x7e {
			p.state = psText
			return arrowKey(b)
		}
		if b == 0x1b {
			// An unfinished sequence (Alt+[ sends just ESC [) must not
			// swallow the key that follows: this ESC starts a new one.
			p.state = psEsc
		} else if b < 0x20 {
			p.state = psText
		}
		return keyNone
	case psSS3:
		if b == 0x1b { // same for an unfinished ESC O (Alt+Shift+o)
			p.state = psEsc
			return keyNone
		}
		p.state = psText
		return arrowKey(b)
	}
	switch b {
	case 0x1b:
		p.state = psEsc
	case '\r', '\n':
		return keyEnter
	}
	return keyNone
}

func arrowKey(final byte) key {
	switch final {
	case 'A':
		return keyUp
	case 'B':
		return keyDown
	case 'C':
		return keyRight
	case 'D':
		return keyLeft
	}
	return keyNone
}

// console reads keys from the terminal.
type console struct {
	in   io.Reader
	pid1 bool
	p    keyParser
	buf  [64]byte
	n, i int
}

// next blocks until one of the five keys is pressed. As PID 1 it never gives
// up: a read error just means "try again". In dev mode end of input and
// Ctrl+C end the program.
func (c *console) next() key {
	for {
		if c.i == c.n {
			n, _ := c.in.Read(c.buf[:])
			if n <= 0 {
				if !c.pid1 {
					return keyQuit
				}
				time.Sleep(200 * time.Millisecond)
				continue
			}
			c.n, c.i = n, 0
		}
		b := c.buf[c.i]
		c.i++
		if b == 0x03 && !c.pid1 {
			return keyQuit
		}
		if k := c.p.feed(b); k != keyNone {
			return k
		}
	}
}

func ioctlTermios(fd int, req uintptr, t *syscall.Termios) bool {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(unsafe.Pointer(t)))
	return e == 0
}

// makeRaw switches the terminal to unbuffered input without echo, so that
// arrow keys arrive at once and nothing typed shows up on the screen. Output
// processing stays on. The returned function restores the previous mode; it
// does nothing if fd is not a terminal.
func makeRaw(fd int) (restore func()) {
	var t syscall.Termios
	if !ioctlTermios(fd, syscall.TCGETS, &t) {
		return func() {}
	}
	old := t
	t.Iflag &^= syscall.BRKINT | syscall.ICRNL | syscall.INLCR | syscall.IGNCR | syscall.ISTRIP | syscall.IXON
	t.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	t.Cc[syscall.VMIN] = 1
	t.Cc[syscall.VTIME] = 0
	ioctlTermios(fd, syscall.TCSETS, &t)
	return func() { ioctlTermios(fd, syscall.TCSETS, &old) }
}
