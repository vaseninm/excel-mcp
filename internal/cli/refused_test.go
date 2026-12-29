package cli

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestConnectionRefusedRecognizesTheSystemError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err == nil {
		_ = connection.Close()
		t.Skip("another program took the released port")
	}
	if !connectionRefused(err) {
		t.Fatalf("closed port was not recognized: %v", err)
	}
	if connectionRefused(errors.New("connection refused")) || connectionRefused(context.DeadlineExceeded) {
		t.Fatal("an unrelated error was taken for a closed port")
	}
}
