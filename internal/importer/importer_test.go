package importer

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/sayafx/moonpsalms-go/internal/works"
)

type upsertFunc func(context.Context, works.ImportAggregate) (works.ImportResult, error)

func (f upsertFunc) UpsertFromImport(ctx context.Context, a works.ImportAggregate) (works.ImportResult, error) {
	return f(ctx, a)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

func TestRunCancellation(t *testing.T) {
	for _, tt := range []struct {
		name          string
		serviceErr    error
		cancelContext bool
	}{
		{"service canceled", fmt.Errorf("transaction: %w", context.Canceled), false},
		{"service deadline", fmt.Errorf("transaction: %w", context.DeadlineExceeded), false},
		{"context canceled", errors.New("connection closed"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			service := upsertFunc(func(context.Context, works.ImportAggregate) (works.ImportResult, error) {
				calls++
				if calls == 1 {
					return works.ImportResult{Status: "created"}, nil
				}
				if tt.cancelContext {
					cancel()
				}
				return works.ImportResult{}, tt.serviceErr
			})
			line := goldenLines(t)[0]
			input := bytes.Join([][]byte{line, line, line}, []byte("\n"))
			report, err := Run(ctx, bytes.NewReader(input), service, "galgame", MediaOptions{})
			want := tt.serviceErr
			if tt.cancelContext {
				want = context.Canceled
			}
			if !errors.Is(err, want) || calls != 2 || report.Created != 1 || report.Failed != 0 || len(report.Details) != 1 {
				t.Fatalf("cancel import: got report=%+v err=%v calls=%d, want created=1 failed=0 details=1 calls=2 err=%v", report, err, calls, want)
			}
		})
	}
	for _, atEOF := range []bool{false, true} {
		t.Run(fmt.Sprintf("empty input canceled at EOF=%t", atEOF), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if !atEOF {
				cancel()
			}
			reader := readerFunc(func([]byte) (int, error) { cancel(); return 0, io.EOF })
			report, err := Run(ctx, reader, nil, "galgame", MediaOptions{})
			if !errors.Is(err, context.Canceled) || report.Total != 0 || report.Failed != 0 || len(report.Details) != 0 {
				t.Fatalf("canceled empty input: got %+v err=%v, want empty report and context.Canceled", report, err)
			}
		})
	}
}

func TestRunReaderErrors(t *testing.T) {
	sentinel := errors.New("input unavailable")
	for _, tt := range []struct {
		name  string
		input io.Reader
		want  error
	}{
		{"read failure", readerFunc(func([]byte) (int, error) { return 0, sentinel }), sentinel},
		{"line too long", strings.NewReader(strings.Repeat("x", 16*1024*1024)), bufio.ErrTooLong},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Run(context.Background(), tt.input, nil, "galgame", MediaOptions{})
			if !errors.Is(err, tt.want) {
				t.Fatalf("read error: got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestRunOptionsAndWriteReport(t *testing.T) {
	for _, tt := range []struct {
		name    string
		channel string
		opts    MediaOptions
	}{
		{"invalid channel", "unknown", MediaOptions{}},
		{"negative max screenshots", "galgame", MediaOptions{MaxScreenshots: -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Run(t.Context(), strings.NewReader(""), nil, tt.channel, tt.opts); err == nil {
				t.Fatalf("Run(%q, %+v): got err=nil, want error", tt.channel, tt.opts)
			}
		})
	}
	var out bytes.Buffer
	if err := WriteReport(&out, Report{Total: 1, Created: 1, Details: []Detail{{Line: 1, Status: "created"}}}); err != nil {
		t.Fatalf("WriteReport: got %v, want nil", err)
	}
	if !strings.Contains(out.String(), `"created": 1`) {
		t.Fatalf("WriteReport output: got %q, want formatted JSON report", out.String())
	}
}
