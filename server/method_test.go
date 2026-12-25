// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// withPump runs test with a server that has Main.pump of the type FB_Pump.
func withPump(t *testing.T, opts []server.Option, test func(t *testing.T, b *bench, d *client.Device, types *client.Types)) {
	t.Helper()
	in, out := adscodec.ParameterFlagIn, adscodec.ParameterFlagOut
	run(t, opts, func(t *testing.T, b *bench) {
		if err := b.AddTypes(adscodec.DataType{Name: "FB_Pump", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods,
			Members: []adscodec.DataType{{Name: "speed", Type: "INT", DataType: 2, Size: 2}},
			Methods: []adscodec.Method{
				{Name: "Start", ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33, Parameters: []adscodec.Parameter{
					{Name: "speed", Type: "INT", DataType: 2, Size: 2, Flags: in}, {Name: "job", Type: "DINT", DataType: 3, Size: 4, Flags: out}}},
				{Name: "Stop"},
				{Name: "Address", Parameters: []adscodec.Parameter{{Name: "p", Type: "POINTER TO INT", Size: 8, Flags: in}}},
				{Name: "Large", Parameters: []adscodec.Parameter{{Name: "s", Type: "STRING(60000)", DataType: 30, Size: 60001, Flags: in}}},
			}}); err != nil {
			t.Fatal(err)
		}
		if err := b.AddSymbol(server.Symbol{Name: "Main.pump", Type: "FB_Pump"}); err != nil {
			t.Fatal(err)
		}
		d := dial(t, b)
		types, err := d.Types(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		test(t, b, d, types)
	})
}

var undetected = client.AllowUndetectedOnlineChange()

func TestMethods(t *testing.T) {
	withPump(t, nil, func(t *testing.T, b *bench, d *client.Device, types *client.Types) {
		ctx := t.Context()
		call := func(method string, inputs map[string]any) (client.MethodResult, error) {
			return d.CallMethod(ctx, types, "main.PUMP", method, inputs, undetected)
		}
		_, err := call("Stop", nil)
		code(t, "no handler", err, adscodec.CodeServiceNotSupported)
		var got []server.Call
		start := func(_ context.Context, c server.Call) (server.Result, error) {
			got = append(got, c)
			speed := c.Inputs["speed"].(int64)
			// A handler changes symbols as the application does, also those that
			// clients cannot write.
			return server.Result{Return: true, Outputs: map[string]any{"job": 7}}, b.SetValue("Main.pump.speed", []byte{byte(speed), byte(speed >> 8)})
		}
		stops := 0
		for name, fn := range map[string]server.MethodHandler{"START": start, "stop": func(context.Context, server.Call) (server.Result, error) { stops++; return server.Result{}, nil }} {
			if err := b.HandleMethod("MAIN.pump", name, fn); err != nil {
				t.Fatal(err)
			}
		}
		if r, err := call("Start", map[string]any{"speed": 1200}); err != nil || !reflect.DeepEqual(r, client.MethodResult{Return: true, Outputs: map[string]any{"job": int64(7)}}) {
			t.Error(r, err)
		}
		if len(got) != 1 || got[0].Symbol != "Main.pump" || got[0].Method != "Start" || got[0].Request.Command != adscodec.CmdReadWrite || !reflect.DeepEqual(got[0].Inputs, map[string]any{"speed": int64(1200)}) {
			t.Errorf("%+v", got)
		}
		if v, err := d.ReadTyped(ctx, types, "Main.pump.speed"); err != nil || v != int64(1200) {
			t.Error(v, err)
		}
		if r, err := call("Stop", nil); err != nil || r.Return != nil || len(r.Outputs) != 0 || stops != 1 {
			t.Error(r, err, stops)
		}
		if err := b.HandleMethod("Main.pump", "Stop", nil); err != nil {
			t.Error(err)
		}
		_, err = call("Stop", nil)
		code(t, "handler taken away", err, adscodec.CodeServiceNotSupported)
		synctest.Wait()
		if got, want := b.kinds()[1:], []string{"ChangeRefused(0x701)", "ChangeDone", "ChangeDone", "ChangeRefused(0x701)"}; !reflect.DeepEqual(got, want) {
			t.Errorf("events %v", got)
		}
	})
}

// The sizes are checked before the handler runs, and its result after.
func TestMethodRequests(t *testing.T) {
	withPump(t, nil, func(t *testing.T, b *bench, d *client.Device, types *client.Types) {
		ctx, calls := t.Context(), 0
		var answer server.Result
		var failure error
		if err := b.HandleMethod("Main.pump", "Start", func(context.Context, server.Call) (server.Result, error) { calls++; return answer, failure }); err != nil {
			t.Fatal(err)
		}
		b1, err := d.ReadWrite(ctx, adscodec.GroupHandleByName, 0, 4, []byte("Main.Pump#start\x00"))
		if err != nil {
			t.Fatal(err)
		}
		h, _ := adscodec.ParseHandle(b1)
		raw := func(room int, in ...byte) ([]byte, error) {
			return d.ReadWrite(ctx, adscodec.GroupValueByHandle, h, room, in)
		}
		for name, try := range map[string]func() error{
			"no input":    func() error { _, err := raw(5); return err },
			"short input": func() error { _, err := raw(5, 1); return err },
			"long input":  func() error { _, err := raw(5, 1, 2, 3); return err },
			"no room":     func() error { _, err := raw(4, 1, 2); return err },
		} {
			code(t, name, try(), adscodec.CodeInvalidSize)
		}
		_, err = d.Read(ctx, adscodec.GroupValueByHandle, h, 2)
		code(t, "read", err, adscodec.CodeSymbolNotFound)
		code(t, "write", d.Write(ctx, adscodec.GroupValueByHandle, h, []byte{1, 2}), adscodec.CodeSymbolNotFound)
		_, err = d.Subscribe(ctx, client.SubscribeRequest{Group: adscodec.GroupValueByHandle, Offset: h, Length: 2, Mode: adscodec.TransOnChange}, func(client.Sample) {})
		code(t, "subscribe", err, adscodec.CodeSymbolNotFound)
		sum, err := d.SumReadWrite(ctx, []adscodec.ReadWriteRequest{{Group: adscodec.GroupValueByHandle, Offset: h, ReadLength: 5, Data: []byte{1, 2}}})
		if err != nil || sum[0].Err() == nil {
			t.Error("in a sum command:", sum, err)
		}
		for _, name := range []string{"Main.pump#Other", "Main.other#Start", "Main.rw#Start", "#Start", "Main.pump#", "Main.pump#Start#", "Main.pump##Start", "Main.pump#Start#Start"} {
			_, err := d.ReadWrite(ctx, adscodec.GroupHandleByName, 0, 4, []byte(name+"\x00"))
			code(t, name, err, adscodec.CodeSymbolNotFound)
		}
		_, err = d.Symbol(ctx, "Main.pump#Start")
		code(t, "entry", err, adscodec.CodeSymbolNotFound)
		if calls != 0 {
			t.Fatalf("%d calls", calls)
		}
		// More room than needed is fine.
		answer = server.Result{Return: true, Outputs: map[string]any{"job": 1}}
		if out, err := raw(100, 1, 2); err != nil || len(out) != 5 {
			t.Errorf("%x, %v", out, err)
		}
		for name, r := range map[string]server.Result{"nothing": {}, "no output": {Return: true}, "type": {Return: 1.5, Outputs: map[string]any{"job": 1}}, "range": {Return: true, Outputs: map[string]any{"job": int64(1 << 40)}}} {
			answer = r
			_, err := raw(5, 1, 2)
			code(t, name, err, adscodec.CodeDeviceError)
			synctest.Wait()
			b.mu.Lock()
			if e := b.events[len(b.events)-1]; e.Kind != server.ChangeRefused || e.Code != adscodec.CodeDeviceError || !strings.Contains(e.Reason, "does not fit") {
				t.Errorf("%s: %+v", name, e)
			}
			b.mu.Unlock()
		}
		failure = errors.New("not a code")
		_, err = raw(5, 1, 2)
		code(t, "error", err, adscodec.CodeDeviceError)
		failure = adscodec.CodeBusy
		_, err = raw(5, 1, 2)
		code(t, "code", err, adscodec.CodeBusy)
		if err := d.Write(ctx, adscodec.GroupReleaseHandle, 0, b1); err != nil {
			t.Error(err)
		}
		if calls != 7 {
			t.Errorf("%d calls", calls)
		}
	})
}

// A handler that takes too long may have done its work: the client is told that
// the outcome is unknown.
func TestMethodTimeout(t *testing.T) {
	withPump(t, []server.Option{server.WithHandlerTimeout(time.Second)}, func(t *testing.T, b *bench, d *client.Device, types *client.Types) {
		if err := b.HandleMethod("Main.pump", "Stop", func(ctx context.Context, _ server.Call) (server.Result, error) {
			<-ctx.Done()
			return server.Result{}, nil
		}); err != nil {
			t.Fatal(err)
		}
		_, err := d.CallMethod(t.Context(), types, "Main.pump", "Stop", nil, undetected)
		code(t, "timeout", err, adscodec.CodeDeviceTimeout)
		if !errors.Is(err, client.ErrOutcomeUnknown) {
			t.Error(err)
		}
	})
}

func TestHandleMethodRefused(t *testing.T) {
	withPump(t, []server.Option{server.WithLimits(server.Limits{FrameData: 1 << 16})}, func(t *testing.T, b *bench, _ *client.Device, _ *client.Types) {
		fn := func(context.Context, server.Call) (server.Result, error) { return server.Result{}, nil }
		for name, want := range map[string]error{"Other": adscodec.ErrNoMethod, "Address": adscodec.ErrUnsupportedType, "Large": adscodec.ErrTypeLimit} {
			if err := b.HandleMethod("Main.pump", name, fn); !errors.Is(err, want) || !errors.Is(err, server.ErrSymbol) {
				t.Errorf("%s: %v", name, err)
			}
		}
		if err := b.HandleMethod("Main.none", "Stop", fn); !errors.Is(err, adscodec.ErrNoMethod) {
			t.Error(err)
		}
	})
}
