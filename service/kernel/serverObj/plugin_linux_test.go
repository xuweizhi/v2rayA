package serverObj

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/v2rayA/v2rayA/conf"
)

func TestPluginHelpersRespectLimits(t *testing.T) {
	const secret = "private-link-data"
	t.Run("deadline terminates shell and child", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		started := time.Now()
		_, err := pluginHelper(ctx, "/bin/sh", "-c", "sleep 10 & wait")
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
			t.Fatalf("helper didn't honor deadline: %v", err)
		}
	})
	t.Run("oversized stdout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		b, err := pluginHelper(ctx, "/bin/sh", "-c", "head -c 1048577 /dev/zero; sleep 10")
		if !errors.Is(err, ErrPluginOutputLimit) || len(b) != 0 {
			t.Fatalf("got %d bytes, err=%v", len(b), err)
		}
	})
	t.Run("no stderr in errors", func(t *testing.T) {
		_, err := pluginHelper(t.Context(), "/bin/sh", "-c", "echo "+secret+" >&2; exit 2")
		if err == nil || strings.Contains(err.Error(), secret) {
			t.Fatal("missing error or private data in diagnostics")
		}
	})
	t.Run("invalid parser result stays private", func(t *testing.T) {
		env := conf.GetEnvironmentConfig()
		previous := env.PluginManager
		t.Cleanup(func() { env.PluginManager = previous })
		env.PluginManager = filepath.Join(t.TempDir(), "manager")
		if err := os.WriteFile(env.PluginManager, []byte("#!/bin/sh\necho "+secret+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		for _, scheme := range []string{PluginManagerScheme, "custom-adapter"} {
			_, err := NewFromLinkContext(t.Context(), scheme, scheme+"://"+secret)
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Fatal("invalid plugin output was accepted or leaked")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if _, err := NewFromLinkContext(ctx, scheme, scheme+"://example"); !errors.Is(err, context.Canceled) {
				t.Fatalf("parse didn't honor cancellation: %v", err)
			}
			if _, err := (&Plugin{}).Configuration(PriorInfo{Context: ctx, PluginPort: 1}); !errors.Is(err, context.Canceled) {
				t.Fatalf("configuration didn't honor cancellation: %v", err)
			}
		}
	})
}
