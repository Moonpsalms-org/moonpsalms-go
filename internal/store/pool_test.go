package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

func TestNewPoolBoundsInitialPing(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: got %v, want nil", err)
	}
	serverDone := make(chan error, 1)
	pingReceived := make(chan struct{}, 1)
	go func() {
		serverDone <- func() error {
			connection, err := listener.Accept()
			if err != nil {
				return err
			}
			defer connection.Close()
			if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return err
			}
			backend := pgproto3.NewBackend(connection, connection)
			if _, err := backend.ReceiveStartupMessage(); err != nil {
				return err
			}
			backend.Send(&pgproto3.AuthenticationOk{})
			backend.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: "18.0"})
			backend.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
			backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			if err := backend.Flush(); err != nil {
				return err
			}
			// Accept startup normally, then leave the first liveness query unanswered.
			if _, err := backend.Receive(); err != nil {
				return err
			}
			pingReceived <- struct{}{}
			cancelDone := make(chan error, 1)
			go func() {
				cancelDone <- func() error {
					cancelConnection, err := listener.Accept()
					if err != nil {
						return err
					}
					defer cancelConnection.Close()
					if err := cancelConnection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
						return err
					}
					// PostgreSQL acknowledges cancellation by closing this separate connection.
					if _, err := pgproto3.NewBackend(cancelConnection, cancelConnection).ReceiveStartupMessage(); err != nil {
						return err
					}
					backend.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "57014", Message: "query canceled"})
					backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
					return backend.Flush()
				}()
			}()
			for {
				message, err := backend.Receive()
				if errors.Is(err, io.EOF) {
					return <-cancelDone
				}
				if err != nil {
					return errors.Join(err, <-cancelDone)
				}
				if _, ok := message.(*pgproto3.Terminate); ok {
					return <-cancelDone
				}
			}
		}()
	}()
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Errorf("close listener: got %v, want nil", err)
		}
		if err := <-serverDone; err != nil {
			t.Errorf("stub PostgreSQL server: got %v, want nil", err)
		}
	})
	// The parent deadline detects a missing initial Ping timeout without hanging.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	started := time.Now()
	pool, err := newPool(ctx, fmt.Sprintf("postgres://example@%s/moon?sslmode=disable", listener.Addr()), 50*time.Millisecond)
	if pool != nil {
		pool.Close()
	}
	if err == nil || pool != nil {
		t.Fatalf("NewPool: got pool=%v err=%v, want nil pool and a liveness error", pool, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Ping error: got %v, want deadline exceeded", err)
	}
	select {
	case <-pingReceived:
	default:
		t.Fatal("initial Ping: got no query, want a liveness query after successful startup")
	}
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Fatalf("initial Ping duration: got %v, want less than 1s with a 50ms child deadline", elapsed)
	}
}

func TestPoolErrors(t *testing.T) {
	t.Run("invalid URL", func(t *testing.T) {
		_, err := NewPool(context.Background(), "postgres://example:example-password@[invalid")
		if err == nil || strings.Contains(err.Error(), "example-password") {
			t.Fatalf("parse error: got %v, want sanitized error", err)
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := NewPool(ctx, "postgres://example:example-password@127.0.0.1/moon?sslmode=disable")
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "example-password") {
			t.Fatalf("connect error: got %v, want sanitized cancellation", err)
		}
	})
	t.Run("typed cause", func(t *testing.T) {
		cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("example-password")}
		err := poolFailure("connect database", cause, "example-password")
		var got *net.OpError
		if !errors.As(err, &got) || got != cause || !errors.Is(err, cause) || strings.Contains(err.Error(), "example-password") {
			t.Fatalf("connection error: got %v, want preserved cause and sanitized text", err)
		}
	})
}
