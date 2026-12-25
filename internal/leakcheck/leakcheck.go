// SPDX-License-Identifier: MIT

// Package leakcheck finds goroutines of this module that a test left behind.
// Tests in a testing/synctest bubble do not need it: the bubble fails on them.
package leakcheck

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// Check fails t when goroutines that package client, discovery or server started still
// run at its end. Call it first, so that it runs after every other cleanup.
func Check(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		var left []string
		for range 100 {
			if left = running(); len(left) == 0 {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Errorf("%d goroutines left:\n%s", len(left), strings.Join(left, "\n\n"))
	})
}

func running() (left []string) {
	b := make([]byte, 1<<20)
	b = b[:runtime.Stack(b, true)]
	for g := range strings.SplitSeq(string(b), "\n\n") {
		_, by, _ := strings.Cut(g, "created by ")
		for _, p := range []string{"client", "discovery", "server"} {
			if strings.HasPrefix(by, "github.com/otfabric/go-ads/"+p+".") {
				left = append(left, g)
			}
		}
	}
	return left
}
