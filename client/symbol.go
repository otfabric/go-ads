// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"fmt"
	"sync/atomic"

	"github.com/otfabric/go-ads/adscodec"
)

// maxSymbolEntry bounds the entry of one symbol: three texts and more.
const maxSymbolEntry = 4096

// Symbols reads the symbol table of the device. It can be large: the answer
// has to fit one frame, see [Limits].
func (d *Device) Symbols(ctx context.Context) ([]adscodec.Symbol, error) {
	b, err := d.Read(ctx, adscodec.GroupUploadInfo2, 0, adscodec.UploadInfoLen)
	if err != nil {
		return nil, err
	}
	info, err := adscodec.ParseUploadInfo(b)
	if err != nil {
		return nil, d.invalid("read symbols", err)
	}
	if uint64(info.Symbols) > uint64(d.c.cfg.limits.Symbols) || uint64(info.SymbolBytes) > uint64(d.c.cfg.limits.FrameData) {
		return nil, fmt.Errorf("read symbols %s: %w: the device has %d symbols in %d bytes", d.addr, ErrLimit, info.Symbols, info.SymbolBytes)
	}
	if info.Symbols == 0 {
		return nil, nil
	}
	b, err = d.Read(ctx, adscodec.GroupSymbolUpload, 0, int(info.SymbolBytes))
	if err != nil {
		return nil, err
	}
	symbols, err := adscodec.ParseSymbols(b, info.Symbols)
	if err != nil {
		return nil, d.invalid("read symbols", err)
	}
	return symbols, nil
}

// Symbol reads the entry of one symbol. An unknown name gives
// [adscodec.CodeSymbolNotFound].
func (d *Device) Symbol(ctx context.Context, name string) (adscodec.Symbol, error) {
	request, err := nameData(name)
	if err != nil {
		return adscodec.Symbol{}, err
	}
	b, err := d.ReadWrite(ctx, adscodec.GroupInfoByNameEx, 0, maxSymbolEntry, request)
	if err != nil {
		return adscodec.Symbol{}, fmt.Errorf("symbol %q: %w", name, err)
	}
	s, _, err := adscodec.ParseSymbol(b)
	if err != nil {
		return s, d.invalid("read symbol", err)
	}
	return s, nil
}

// nameData encodes a symbol name with its terminator.
func nameData(name string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("%w: empty symbol name", ErrNotSent)
	}
	b, err := adscodec.EncodeValue(fmt.Sprintf("STRING(%d)", len([]rune(name))), name)
	if err != nil {
		return nil, fmt.Errorf("%w: symbol name: %w", ErrNotSent, err)
	}
	return b, nil
}

// Handle is a symbol opened for repeated access. The device keeps it until
// Close or, on most devices, the end of the connection. It belongs to the
// connection of its client and cannot be used on another.
//
// After an online change of a PLC program, the device refuses a handle with
// [adscodec.CodeSymbolVersionInvalid]: close it and open the symbol again.
type Handle struct {
	d      *Device
	symbol adscodec.Symbol
	handle uint32
	closed atomic.Bool
}

// Open gets a handle for a symbol.
func (d *Device) Open(ctx context.Context, name string) (*Handle, error) {
	request, err := nameData(name)
	if err != nil {
		return nil, err
	}
	symbol, err := d.Symbol(ctx, name)
	if err != nil {
		return nil, err
	}
	if !d.c.takeHandle() {
		return nil, fmt.Errorf("symbol %q: %w: %w: open handles", name, ErrNotSent, ErrLimit)
	}
	b, err := d.ReadWrite(ctx, adscodec.GroupHandleByName, 0, 4, request)
	if err != nil {
		d.c.releaseHandle()
		return nil, fmt.Errorf("symbol %q: %w", name, err)
	}
	h, err := adscodec.ParseHandle(b)
	if err != nil {
		d.c.releaseHandle()
		return nil, d.invalid("open symbol", err)
	}
	return &Handle{d: d, symbol: symbol, handle: h}, nil
}

func (c *Client) takeHandle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.handles >= c.cfg.limits.Handles {
		return false
	}
	c.handles++
	return true
}

func (c *Client) releaseHandle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handles--
}

// Symbol returns the entry of the symbol, as it was when it was opened.
func (h *Handle) Symbol() adscodec.Symbol { return h.symbol }

func (h *Handle) check() error {
	if h.closed.Load() {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, ErrHandleClosed)
	}
	return nil
}

// Read reads the bytes of the symbol.
func (h *Handle) Read(ctx context.Context) ([]byte, error) {
	if err := h.check(); err != nil {
		return nil, err
	}
	return h.d.Read(ctx, adscodec.GroupValueByHandle, h.handle, int(h.symbol.Size))
}

// Write writes the bytes of the symbol.
func (h *Handle) Write(ctx context.Context, data []byte) error {
	if err := h.check(); err != nil {
		return err
	}
	return h.d.Write(ctx, adscodec.GroupValueByHandle, h.handle, data)
}

// ReadValue reads the symbol and converts it with [adscodec.DecodeValue].
func (h *Handle) ReadValue(ctx context.Context) (any, error) {
	if _, err := adscodec.SizeOf(h.symbol.Type); err != nil {
		return nil, fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	b, err := h.Read(ctx)
	if err != nil {
		return nil, err
	}
	return adscodec.DecodeValue(h.symbol.Type, b)
}

// WriteValue converts v with [adscodec.EncodeValue] and writes it.
func (h *Handle) WriteValue(ctx context.Context, v any) error {
	b, err := adscodec.EncodeValue(h.symbol.Type, v)
	if err != nil {
		return fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
	}
	return h.Write(ctx, b)
}

// Subscribe subscribes to the symbol; see [Device.Subscribe]. Group, Offset
// and Length of the request are set by the handle. The subscription ends on
// its own, not with Close of the handle.
func (h *Handle) Subscribe(ctx context.Context, r SubscribeRequest, handler func(Sample)) (*Subscription, error) {
	if err := h.check(); err != nil {
		return nil, err
	}
	r.Group, r.Offset, r.Length = adscodec.GroupValueByHandle, h.handle, int(h.symbol.Size)
	return h.d.Subscribe(ctx, r, handler)
}

// Close releases the handle on the device. The handle cannot be used after
// that, whatever the result. Close is safe to call more than once and from
// multiple goroutines; only the first call sends something.
func (h *Handle) Close(ctx context.Context) error {
	if h.closed.Swap(true) {
		return nil
	}
	h.d.c.releaseHandle()
	return h.d.Write(ctx, adscodec.GroupReleaseHandle, 0, adscodec.AppendHandle(nil, h.handle))
}

// ReadValue reads a symbol once; see [Handle.ReadValue]. For repeated access
// [Device.Open] is faster.
func (d *Device) ReadValue(ctx context.Context, name string) (any, error) {
	h, err := d.Open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer h.release(ctx)
	return h.ReadValue(ctx)
}

// WriteValue writes a symbol once; see [Handle.WriteValue].
func (d *Device) WriteValue(ctx context.Context, name string, v any) error {
	h, err := d.Open(ctx, name)
	if err != nil {
		return err
	}
	defer h.release(ctx)
	return h.WriteValue(ctx, v)
}

// release closes the handle even when ctx ended. Its error does not change the
// result of the operation before it; the device is left with one handle more.
func (h *Handle) release(ctx context.Context) {
	if err := h.Close(context.WithoutCancel(ctx)); err != nil {
		h.d.c.logRelease(err)
	}
}
