package main

import (
	"errors"
	"io"
	"strings"
	"testing"
)

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestReadAdminCredentials(t *testing.T) {
	const password = "test-password-only"
	maxPassword := strings.Repeat("p", 128)
	for _, tt := range []struct {
		name      string
		args      []string
		input     io.Reader
		env, want string
		invalid   bool
	}{
		{"environment", []string{"--username", "admin"}, strings.NewReader(""), password, password, false},
		{"trimmed username", []string{"--username", " admin "}, strings.NewReader(""), password, password, false},
		{"stdin LF", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(password + "\n"), "", password, false},
		{"stdin CRLF", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(password + "\r\n"), "", password, false},
		{"stdin EOF", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(password), "", password, false},
		{"stdin max 128-byte CRLF", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(maxPassword + "\r\n"), "", maxPassword, false},
		{"only one line", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(password + "\nignored"), "", password, false},
		{"missing source", []string{"--username", "admin"}, strings.NewReader(""), "", "", true},
		{"conflicting sources", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(password), password, "", true},
		{"password argument", []string{"--username", "admin", "--password", password}, strings.NewReader(""), password, "", true},
		{"positional password", []string{"--username", "admin", password}, strings.NewReader(""), password, "", true},
		{"missing username", []string{"--password-stdin"}, strings.NewReader(password), "", "", true},
		{"short input", []string{"--username", "admin", "--password-stdin"}, strings.NewReader("short\n"), "", "", true},
		{"129-byte input", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(strings.Repeat("p", 129) + "\n"), "", "", true},
		{"oversized input", []string{"--username", "admin", "--password-stdin"}, strings.NewReader(strings.Repeat("p", 10000)), "", "", true},
		{"stdin read error", []string{"--username", "admin", "--password-stdin"}, errReader{err: errors.New("stdin closed")}, "", "", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readAdminCredentials(tt.args, tt.input, tt.env)
			if (err != nil) != tt.invalid {
				t.Fatalf("credentials: got err=%v, want invalid=%t", err, tt.invalid)
			}
			if err != nil {
				if strings.Contains(err.Error(), password) {
					t.Fatalf("error exposes password: %v", err)
				}
				return
			}
			if got.username != "admin" {
				t.Fatalf("username: got %q, want %q", got.username, "admin")
			}
			if got.password != tt.want {
				t.Fatalf("password length: got %d bytes, want %d bytes", len(got.password), len(tt.want))
			}
		})
	}
}
