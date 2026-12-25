// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/otfabric/go-ads/adscodec"
)

// maxSymbolEntry bounds the entry of one symbol: three texts and more.
const maxSymbolEntry = 4096

// Symbols reads the symbol table of the device. It can be large: the answer
// has to fit one frame, see [Limits].
func (d *Device) Symbols(ctx context.Context) ([]adscodec.Symbol, error) {
	info, err := d.uploadInfo(ctx)
	if err != nil {
		return nil, err
	}
	if uint64(info.Symbols) > uint64(d.c.cfg.limits.Symbols) || uint64(info.SymbolBytes) > uint64(d.c.cfg.limits.FrameData) {
		return nil, fmt.Errorf("read symbols %s: %w: the device has %d symbols in %d bytes", d.addr, ErrLimit, info.Symbols, info.SymbolBytes)
	}
	if info.Symbols == 0 {
		return nil, nil
	}
	b, err := d.Read(ctx, adscodec.GroupSymbolUpload, 0, int(info.SymbolBytes))
	if err != nil {
		return nil, err
	}
	symbols, err := adscodec.ParseSymbols(b, info.Symbols)
	if err != nil {
		return nil, d.invalid("read symbols", err)
	}
	return symbols, nil
}

func (d *Device) uploadInfo(ctx context.Context) (adscodec.UploadInfo, error) {
	b, err := d.Read(ctx, adscodec.GroupUploadInfo2, 0, adscodec.UploadInfoLen)
	if err != nil {
		return adscodec.UploadInfo{}, err
	}
	info, err := adscodec.ParseUploadInfo(b)
	if err != nil {
		return info, d.invalid("read upload information", err)
	}
	return info, nil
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

// Handle is a symbol opened for repeated access to its bytes, and to values of
// elementary types. [TypedHandle] is the one for access with a type table. The device keeps it until
// Close or, on most devices, the end of the connection. It belongs to the
// connection of its client and cannot be used on another.
//
// After an online change of a PLC program, the device can refuse a handle with
// [adscodec.CodeSymbolVersionInvalid]: close it and open the symbol again.
type Handle struct {
	d      *Device
	symbol adscodec.Symbol
	handle uint32

	mu     sync.Mutex
	closed bool
	active int           // operations that use the handle now
	idle   chan struct{} // closed when active is 0 after Close; nil when Close need not wait
}

// Open gets a handle for a symbol, and then reads its entry, so that the entry
// is never older than the handle. When the entry cannot be read, it releases the
// handle. An error with [ErrNoHandle] is from the request for the handle.
func (d *Device) Open(ctx context.Context, name string) (*Handle, error) {
	h, err := d.getHandle(ctx, name)
	if err != nil {
		return nil, err
	}
	if h.symbol, err = d.Symbol(ctx, name); err != nil {
		h.release(ctx)
		return nil, err
	}
	return h, nil
}

// getHandle returns a handle without the entry of its symbol.
func (d *Device) getHandle(ctx context.Context, name string) (*Handle, error) {
	request, err := nameData(name)
	if err != nil {
		return nil, err
	}
	if !d.c.takeHandles(1) {
		return nil, fmt.Errorf("symbol %q: %w: %w: open handles", name, ErrNotSent, ErrLimit)
	}
	b, err := d.ReadWrite(ctx, adscodec.GroupHandleByName, 0, 4, request)
	if err != nil {
		d.c.releaseHandles(1)
		return nil, fmt.Errorf("symbol %q: %w", name, noHandle(err))
	}
	number, err := adscodec.ParseHandle(b)
	if err != nil {
		d.c.releaseHandles(1)
		return nil, d.invalid("open symbol", err)
	}
	return &Handle{d: d, handle: number, symbol: adscodec.Symbol{Name: name}}, nil
}

// noHandle adds ErrNoHandle to an error that the device answered with.
func noHandle(err error) error {
	if _, ok := errors.AsType[adscodec.ReturnCode](err); ok {
		return fmt.Errorf("%w: %w", ErrNoHandle, err)
	}
	return err
}

func (c *Client) takeHandles(n int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if n > c.cfg.limits.Handles-c.handles {
		return false
	}
	c.handles += n
	return true
}

func (c *Client) releaseHandles(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handles -= n
}

// Symbol returns the entry of the symbol, as it was when it was opened.
func (h *Handle) Symbol() adscodec.Symbol { return h.symbol }

// use starts an operation with the handle. Close releases the handle after
// done: the device may give a released number to another symbol.
func (h *Handle) use() (done func(), err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, fmt.Errorf("symbol %q: %w: %w", h.symbol.Name, ErrNotSent, ErrHandleClosed)
	}
	h.active++
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.active--; h.active == 0 && h.idle != nil {
			close(h.idle)
		}
	}, nil
}

// Read reads the bytes of the symbol.
func (h *Handle) Read(ctx context.Context) ([]byte, error) {
	done, err := h.use()
	if err != nil {
		return nil, err
	}
	defer done()
	return h.d.Read(ctx, adscodec.GroupValueByHandle, h.handle, int(h.symbol.Size))
}

// Write writes the bytes of the symbol.
func (h *Handle) Write(ctx context.Context, data []byte) error {
	done, err := h.use()
	if err != nil {
		return err
	}
	defer done()
	return h.d.Write(ctx, adscodec.GroupValueByHandle, h.handle, data)
}

// ReadValue reads the symbol and converts it with [adscodec.DecodeValue]. It
// takes elementary types and strings, and no type table; [TypedHandle.Read] takes
// the others too.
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

// WriteValue converts v with [adscodec.EncodeValue] and writes it. It takes
// elementary types and strings, and no type table; [TypedHandle.Write] takes the
// others too. It does not check whether the program changed.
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
	done, err := h.use()
	if err != nil {
		return nil, err
	}
	defer done()
	r.Group, r.Offset, r.Length = adscodec.GroupValueByHandle, h.handle, int(h.symbol.Size)
	return h.d.Subscribe(ctx, r, handler)
}

// Close releases the handle on the device. The handle cannot be used after
// that, whatever the result. Operations that already use it go on, and Close
// waits for them first: when ctx ends before they do, Close fails with
// [ErrNotSent] and the device keeps the handle.
//
// Close is safe to call more than once and from multiple goroutines; only the
// first call sends something.
func (h *Handle) Close(ctx context.Context) error {
	first, idle := h.end()
	if !first {
		return nil
	}
	defer h.d.c.releaseHandles(1)
	if idle != nil {
		if err := wait(ctx, idle); err != nil {
			return fmt.Errorf("close symbol %q: %w: %w", h.symbol.Name, ErrNotSent, err)
		}
	}
	return h.d.Write(ctx, adscodec.GroupReleaseHandle, 0, adscodec.AppendHandle(nil, h.handle))
}

// end makes sure that no operation starts with the handle any more. first is
// false when that was already so. idle is closed when the operations that use
// the handle have ended; it is nil when there are none.
func (h *Handle) end() (first bool, idle <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false, nil
	}
	h.closed = true
	if h.active > 0 {
		h.idle = make(chan struct{})
		return true, h.idle
	}
	return true, nil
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

// WriteValue writes a symbol once; see [Handle.WriteValue]. When the symbol
// cannot be opened, the error matches [ErrNotSent] and the cause.
func (d *Device) WriteValue(ctx context.Context, name string, v any) error {
	h, err := d.Open(ctx, name)
	if err != nil {
		return &notWritten{name, "open the symbol", err}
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
