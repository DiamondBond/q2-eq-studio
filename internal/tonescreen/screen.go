// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

package tonescreen

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"syscall"
	"unsafe"

	"github.com/DiamondBond/q2-eq-studio/internal/q2"
)

// The Q2's panel is portrait, 320 × 375, and is seen turned: a view of 375 × 320, its x the panel's y
// (the panel turned anticlockwise, as the Q2's Videos app has it).
const (
	pageW, pageH = 320, 375
	viewW, viewH = pageH, pageW
)

// The framebuffer's ioctls (the numbers are the same on the Q2's kernel).
const (
	fbVarInfo = 0x4600 // FBIOGET_VSCREENINFO
	fbFixInfo = 0x4602 // FBIOGET_FSCREENINFO
	fbPan     = 0x4606 // FBIOPAN_DISPLAY
)

// message is the screen while the tone has the Q2's output: how to give it back, white on black.
func message() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, viewW, viewH))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.Black), image.Point{}, draw.Src)
	white := color.RGBA{255, 255, 255, 255}
	for i, line := range []string{"Press and hold", "Back to quit"} {
		drawText(img, (viewW-textWidth(line, 3))/2, viewH/2-24+i*27, 3, white, line)
	}
	return img
}

// screen is where frames go: the Q2's framebuffer, or with Q2_FB set, a PNG file for a PC's run.
type screen struct {
	file string       // Q2_FB: each frame is written here as PNG
	fb   *framebuffer // nil without the Q2's screen: nothing is drawn
}

// openScreen is the screen for file when it is set, else the framebuffer.
func openScreen(file string) *screen {
	if file != "" {
		return &screen{file: file}
	}
	fb, err := openFB("/dev/fb0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "tonescreen:", err)
	}
	return &screen{fb: fb}
}

// show puts img, a view, on the screen.
func (s *screen) show(img *image.RGBA) {
	if s.file != "" {
		var b bytes.Buffer
		png.Encode(&b, img)
		q2.WriteFile(s.file, b.Bytes())
	} else if s.fb != nil {
		s.fb.show(img)
	}
}

// close ends the screen, back on the page that showed at start.
func (s *screen) close() {
	if s.fb != nil {
		s.fb.pan(s.fb.start)
		s.fb.close()
	}
}

// framebuffer is the Q2's screen: two pages of pageH rows one above the other. Each frame is drawn
// into the page not on show, then panned to.
type framebuffer struct {
	f     *os.File
	mem   []byte
	line  int    // bytes a row
	info  []byte // fb_var_screeninfo, panned with
	start uint32 // the page that showed at start, panned back to at the end
	page  uint32 // the page drawn into next
}

// openFB maps the framebuffer when it is the Q2's: 320 × 375 at 32 bits with red at bit 16, and room
// for two pages.
func openFB(path string) (*framebuffer, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	info, fix := make([]byte, 160), make([]byte, 128) // fix is bigger than the Q2's 68 bytes, for a PC's
	err = ioctl(f, fbVarInfo, info)
	if err == nil {
		err = ioctl(f, fbFixInfo, fix)
	}
	le := binary.LittleEndian
	xres, yres, yvirt := le.Uint32(info[0:]), le.Uint32(info[4:]), le.Uint32(info[12:])
	bpp, red := le.Uint32(info[24:]), le.Uint32(info[32:])
	smem, line := le.Uint32(fix[20:]), le.Uint32(fix[44:])
	if err == nil && (xres != pageW || yres != pageH || yvirt < 2*pageH || bpp != 32 || red != 16 ||
		line < 4*pageW || uint64(smem) < 2*pageH*uint64(line)) {
		err = errors.New("the screen isn't 320 × 375 at 32 bits, red at bit 16")
	}
	var mem []byte
	if err == nil {
		mem, err = syscall.Mmap(int(f.Fd()), 0, int(smem), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	b := &framebuffer{f: f, mem: mem, line: int(line), info: info, start: le.Uint32(info[20:])}
	if b.start == 0 { // draw into the page below
		b.page = pageH
	}
	return b, nil
}

// show draws img, a view, turned into the page not on show, then pans to it.
func (b *framebuffer) show(img *image.RGBA) {
	base := int(b.page) * b.line
	for y := 0; y < pageH; y++ { // the view's x
		row := b.mem[base+y*b.line:]
		for x := 0; x < pageW; x++ {
			src := img.Pix[img.PixOffset(y, pageW-1-x):]
			// XRGB8888 little-endian: B, G, R, then a byte unused
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = src[2], src[1], src[0], 0
		}
	}
	b.pan(b.page)
	if b.page == 0 {
		b.page = pageH
	} else {
		b.page = 0
	}
}

// pan shows the page at row off.
func (b *framebuffer) pan(off uint32) {
	binary.LittleEndian.PutUint32(b.info[20:], off)
	ioctl(b.f, fbPan, b.info)
}

// close unmaps the framebuffer.
func (b *framebuffer) close() {
	syscall.Munmap(b.mem)
	b.f.Close()
}

// ioctl is req on f with arg, the struct it fills or reads.
func ioctl(f *os.File, req uintptr, arg []byte) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), req, uintptr(unsafe.Pointer(&arg[0]))); e != 0 {
		return e
	}
	return nil
}
