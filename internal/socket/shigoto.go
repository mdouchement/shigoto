package socket

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"strings"
	"sync"
)

const (
	// ControlCharacter defines the end of socket communication.
	ControlCharacter byte = '\a'
	// ControlCharacterString defines the end of socket communication.
	ControlCharacterString = "\a"
)

// A Socket is used to send and receive signals through socket.
type Socket struct {
	socket string
	mu     sync.Mutex
	closed bool
	close  func() error
}

// New returns a new Socket.
func New(socket string) *Socket {
	return &Socket{
		socket: socket,
	}
}

// Request dials the socket with the given event.
func (s *Socket) Request(event []byte) ([]byte, error) {
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: s.socket, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("could not dial the socket: %w", err)
	}
	defer c.Close()

	_, err = c.Write(append([]byte(event), ControlCharacter))
	if err != nil {
		return nil, fmt.Errorf("could not request the event: %w", err)
	}

	reader := bufio.NewReader(c)
	payload, err := reader.ReadBytes(ControlCharacter)
	if err != nil {
		return nil, err
	}
	return bytes.Trim(payload, ControlCharacterString), nil
}

// Listen opens the socket and wait for incoming events.
func (s *Socket) Listen(handler func(event []byte) []byte) error {
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.socket, Net: "unix"})
	if err != nil {
		return fmt.Errorf("could not open socket: %w", err)
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return s.hide(ln.Close())
	}
	s.close = ln.Close
	s.mu.Unlock()

	for {
		conn, err := ln.Accept()
		if err != nil {
			return s.hide(err)
		}
		reader := bufio.NewReader(conn)
		if event, err := reader.ReadBytes(ControlCharacter); err == nil {
			event = bytes.Trim(event, ControlCharacterString)

			payload := handler(event)
			_, _ = conn.Write(append(payload, ControlCharacter))
		}
		_ = conn.Close()
	}
}

// Close closes the listener if Listen as been called.
func (s *Socket) Close() error {
	s.mu.Lock()
	s.closed = true
	closeFn := s.close
	s.mu.Unlock()

	if closeFn == nil {
		return nil
	}

	return s.hide(closeFn())
}

func (s *Socket) hide(err error) error {
	if err == nil {
		return nil
	}

	if strings.HasSuffix(err.Error(), "use of closed network connection") {
		return nil // Close has been trigged
	}

	return err
}
