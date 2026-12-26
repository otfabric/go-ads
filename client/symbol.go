// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/otfabric/go-ads/adscodec"
)

// Bounds of one entry: of a symbol, with three texts and more, and of a type, with
// all its members and methods.
const (
	maxSymbolEntry = 4096
	maxTypeEntry   = 1 << 16
)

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

// ReadByName reads the value of a symbol with one request (0xF004): at most length
// bytes. The device may send fewer. For repeated access, [Device.Open] costs less.
//
// Nothing tells the type of the bytes, or that the symbol has the size that the
// caller expects. An unknown name gives [adscodec.CodeSymbolNotFound].
func (d *Device) ReadByName(ctx context.Context, name string, length int) ([]byte, error) {
	request, err := nameData(name)
	if err != nil {
		return nil, err
	}
	b, err := d.ReadWrite(ctx, adscodec.GroupValueByName, 0, length, request)
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", name, err)
	}
	return b, nil
}

// Type reads the entry of one type (0xF011). That is less than [Device.Types] on a
// slow link, but not enough to convert a value that has other types in it. The
// entry can have 64 KiB, or as much as fits [Limits].FrameData.
//
// Not every device has the command: this index group is not published.
func (d *Device) Type(ctx context.Context, name string) (adscodec.DataType, error) {
	request, err := nameData(name)
	if err != nil {
		return adscodec.DataType{}, err
	}
	b, err := d.ReadWrite(ctx, adscodec.GroupTypeByName, 0, min(maxTypeEntry, d.c.cfg.limits.FrameData-8), request)
	if err != nil {
		return adscodec.DataType{}, fmt.Errorf("type %q: %w", name, err)
	}
	t, _, err := adscodec.ParseDataType(b)
	if err != nil {
		return t, d.invalid("read type", err)
	}
	return t, nil
}

// nameData encodes the name of a symbol or a type with its terminator.
func nameData(name string) ([]byte, error) {
	if name == "" {
		return nil, fmt.Errorf("%w: empty name", ErrNotSent)
	}
	b, err := adscodec.EncodeValue(fmt.Sprintf("STRING(%d)", len([]rune(name))), name)
	if err != nil {
		return nil, fmt.Errorf("%w: name: %w", ErrNotSent, err)
	}
	return b, nil
}

// Handle is a symbol opened for repeated access to its bytes. It does not convert
// values and does not check whether the PLC program changed: [TypedHandle] does. The device keeps it until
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
func (h *Handle) Symbol() adscodec.Symbol {
	s := h.symbol
	s.Attributes = slices.Clone(s.Attributes)
	return s
}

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

// forget closes the handle without a word to the device, which has it no more. A
// device that numbers its handles anew could have given the number to another one.
func (h *Handle) forget() {
	if first, _ := h.end(); first {
		h.d.c.releaseHandles(1)
	}
}

// release closes the handle even when ctx ended. Its error does not change the
// result of the operation before it; the device is left with one handle more.
func (h *Handle) release(ctx context.Context) {
	if err := h.Close(context.WithoutCancel(ctx)); err != nil {
		h.d.c.logRelease(err)
	}
}
