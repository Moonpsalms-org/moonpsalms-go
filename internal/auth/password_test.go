package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValidateAdminCredentials(t *testing.T) {
	for _, tt := range []struct {
		name, username, password, want string
		field                          string
	}{
		{"trim name", " admin ", "twelve-bytes-password", "admin", ""},
		{"single char name", "a", "123456789012", "a", ""},
		{"unicode name", strings.Repeat("站", 64), strings.Repeat("p", 128), strings.Repeat("站", 64), ""},
		{"empty name", "", "twelve-bytes-password", "", "username"},
		{"whitespace name", " ", "twelve-bytes-password", "", "username"},
		{"invalid UTF-8 name", "\xff", "twelve-bytes-password", "", "username"},
		{"long name", strings.Repeat("a", 65), "twelve-bytes-password", "", "username"},
		{"space in name", "ad min", "twelve-bytes-password", "", "username"},
		{"control in name", "ad\x00min", "twelve-bytes-password", "", "username"},
		{"unicode whitespace", "ad\u2003min", "twelve-bytes-password", "", "username"},
		{"short password", "admin", "short", "", "password"},
		{"11-byte password", "admin", "12345678901", "", "password"},
		{"long password", "admin", strings.Repeat("p", 129), "", "password"},
		{"byte length password", "admin", strings.Repeat("密", 43), "", "password"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateAdminCredentials(tt.username, tt.password)
			var invalid *ValidationError
			if tt.field != "" {
				if !errors.As(err, &invalid) || invalid.Field != tt.field {
					t.Fatalf("validation: got %v, want field %s", err, tt.field)
				}
				if msg := invalid.Error(); msg == "" || (tt.field == "password" && strings.Contains(msg, tt.password)) {
					t.Fatalf("ValidationError.Error(): got %q, want non-empty message without password", msg)
				}
			} else if err != nil || got != tt.want {
				t.Fatalf("validation: got username=%q err=%v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestPasswordHashes(t *testing.T) {
	s := NewService(nil)
	first, err := s.hashPassword(t.Context(), "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.hashPassword(t.Context(), "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !strings.HasPrefix(first, argonPrefix) {
		t.Fatal("password hashes must use independently generated salts and self-describing PHC encoding")
	}
	for _, tt := range []struct {
		name, password, hash string
		valid, badHash       bool
	}{
		{"correct", "correct horse battery staple", first, true, false},
		{"incorrect", "incorrect password", first, false, false},
		{"dummy", "moonpsalms-dummy-password", dummyPasswordHash, true, false},
		{"excessive memory", "password", strings.Replace(first, "m=65536", "m=4294967295", 1), false, true},
		{"unsupported version", "password", strings.Replace(first, "v=19", "v=16", 1), false, true},
		{"missing salt separator", "password", argonPrefix + "onlyonepart", false, true},
		{"invalid encoding", "password", argonPrefix + "bad$bad", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			valid, err := s.verifyPassword(t.Context(), tt.password, tt.hash)
			if valid != tt.valid || (err != nil) != tt.badHash {
				t.Fatalf("verify: got valid=%t err=%v, want valid=%t badHash=%t", valid, err, tt.valid, tt.badHash)
			}
		})
	}
}

func TestHashQueueCancellation(t *testing.T) {
	s := NewService(nil)
	for range 4 {
		s.hashSlots <- struct{}{}
	}
	for _, tt := range []struct {
		name string
		run  func(*testing.T) error
		want error
	}{
		{
			name: "verify deadline exceeded",
			run: func(t *testing.T) error {
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
				defer cancel()
				_, err := s.verifyPassword(ctx, "password", dummyPasswordHash)
				return err
			},
			want: context.DeadlineExceeded,
		},
		{
			name: "hash canceled while waiting",
			run: func(t *testing.T) error {
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				_, err := s.hashPassword(ctx, "password")
				return err
			},
			want: context.Canceled,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(t); !errors.Is(err, tt.want) {
				t.Fatalf("queued hash: got %v, want %v", err, tt.want)
			}
		})
	}
	for range 4 {
		<-s.hashSlots
	}
	if _, err := s.verifyPassword(t.Context(), "password", dummyPasswordHash); err != nil {
		t.Fatalf("hash after queue released: got %v, want nil", err)
	}
}

func TestLoginPasswordOverLimitFastFail(t *testing.T) {
	s := NewService(nil)
	for range 4 {
		s.hashSlots <- struct{}{}
	}
	for _, tt := range []struct {
		name, password string
	}{
		{"129 ASCII bytes", strings.Repeat("p", 129)},
		{"129 UTF-8 bytes", strings.Repeat("密", 43)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := s.Login(t.Context(), "admin", tt.password); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("Login(%d bytes): got %v, want %v", len(tt.password), err, ErrUnauthenticated)
			}
		})
	}
}

func TestUpsertAdminValidationFastFail(t *testing.T) {
	var invalid *ValidationError
	if err := NewService(nil).UpsertAdmin(t.Context(), " ", "short"); !errors.As(err, &invalid) {
		t.Fatalf("UpsertAdmin invalid input: got %v, want *ValidationError", err)
	}
}

func TestTokenHash(t *testing.T) {
	valid := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	service := NewService(nil)
	for _, tt := range []struct {
		name, raw string
	}{
		{"empty", ""},
		{"short", "invalid"},
		{"42 chars", valid[:42]},
		{"44 chars", valid + "A"},
		{"padded", valid + "="},
		{"non-canonical trailing bits", valid[:42] + "B"},
		{"invalid symbol", strings.Repeat("!", 43)},
		{"standard base64 plus", strings.Repeat("+", 43)},
		{"standard base64 slash", strings.Repeat("/", 43)},
		{"trailing newline", valid + "\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := service.Authenticate(t.Context(), tt.raw); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("Authenticate(%q): got %v, want %v", tt.raw, err, ErrUnauthenticated)
			}
			if err := service.Logout(t.Context(), tt.raw); !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("Logout(%q): got %v, want %v", tt.raw, err, ErrUnauthenticated)
			}
		})
	}
	if hash, err := tokenHash(valid); err != nil || len(hash) != 32 {
		t.Fatalf("valid token hash: got length=%d err=%v, want 32 and nil", len(hash), err)
	}
}
