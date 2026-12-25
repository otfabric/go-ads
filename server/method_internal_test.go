// SPDX-License-Identifier: MIT

package server

import (
	"context"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
)

// The handler does not run for a client that is gone, or with inputs that could
// not be converted.
func TestCallNotStarted(t *testing.T) {
	codec, err := (*adscodec.Types)(nil).MethodCodec(adscodec.Method{Name: "Start", Parameters: []adscodec.Parameter{
		{Name: "speed", Type: "INT", DataType: 2, Size: 2, Flags: adscodec.ParameterFlagIn}}})
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	m := method{codec: codec, fn: func(context.Context, Call) (Result, error) { runs++; return Result{}, nil }}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		ctx  context.Context
		data []byte
		want adscodec.ReturnCode
		runs int
	}{
		{gone, []byte{1, 0}, adscodec.CodeDeviceTimeout, 0},
		{t.Context(), []byte{1}, adscodec.CodeInvalidData, 0},
		{t.Context(), []byte{1, 0}, adscodec.CodeOK, 1},
	} {
		code, data, why := m.call(c.ctx, Call{Request: Request{Data: c.data}})
		if code != c.want || len(data) != 0 || why != "" || runs != c.runs {
			t.Errorf("%x: %v, %x, %q, %d runs", c.data, code, data, why, runs)
		}
	}
}
