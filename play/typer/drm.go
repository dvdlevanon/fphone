package main

// Minimal DRM/KMS ("legacy" API) by hand: no libdrm, just ioctls.
// Structs mirror include/uapi/drm/drm_mode.h; sizes are checked in init().

import (
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"syscall"
	"time"
	"unsafe"
)

const (
	iocWrite = 1
	iocRead  = 2
)

func iowr(nr, size uintptr) uintptr {
	return (iocRead|iocWrite)<<30 | size<<16 | 'd'<<8 | nr
}

func ioctl(fd uintptr, req uintptr, arg unsafe.Pointer) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, uintptr(arg))
	if e != 0 {
		return e
	}
	return nil
}

type modeCardRes struct {
	fbIDPtr, crtcIDPtr, connectorIDPtr, encoderIDPtr     uint64
	countFbs, countCrtcs, countConnectors, countEncoders uint32
	minWidth, maxWidth, minHeight, maxHeight             uint32
}

type modeInfo struct {
	clock                                         uint32
	hdisplay, hsyncStart, hsyncEnd, htotal, hskew uint16
	vdisplay, vsyncStart, vsyncEnd, vtotal, vscan uint16
	vrefresh, flags, typ                          uint32
	name                                          [32]byte
}

type modeGetConnector struct {
	encodersPtr, modesPtr, propsPtr, propValuesPtr uint64
	countModes, countProps, countEncoders          uint32
	encoderID, connectorID, connectorType          uint32
	connectorTypeID, connection, mmWidth, mmHeight uint32
	subpixel, pad                                  uint32
}

type modeGetEncoder struct {
	encoderID, encoderType, crtcID, possibleCrtcs, possibleClones uint32
}

type modeCrtc struct {
	setConnectorsPtr                    uint64
	countConnectors, crtcID, fbID, x, y uint32
	gammaSize, modeValid                uint32
	mode                                modeInfo
}

type modeCreateDumb struct {
	height, width, bpp, flags, handle, pitch uint32
	size                                     uint64
}

type modeMapDumb struct {
	handle, pad uint32
	offset      uint64
}

// struct drm_mode_crtc_page_flip
type modePageFlip struct {
	crtcID, fbID, flags, reserved uint32
	userData                      uint64
}

const (
	pageFlipEvent     = 0x01 // DRM_MODE_PAGE_FLIP_EVENT
	eventFlipComplete = 0x02 // DRM_EVENT_FLIP_COMPLETE
)

type modeFbCmd struct {
	fbID, width, height, pitch, bpp, depth, handle uint32
}

var (
	ioGetResources = iowr(0xA0, unsafe.Sizeof(modeCardRes{}))
	ioGetCrtc      = iowr(0xA1, unsafe.Sizeof(modeCrtc{}))
	ioSetCrtc      = iowr(0xA2, unsafe.Sizeof(modeCrtc{}))
	ioGetEncoder   = iowr(0xA6, unsafe.Sizeof(modeGetEncoder{}))
	ioGetConnector = iowr(0xA7, unsafe.Sizeof(modeGetConnector{}))
	ioAddFB        = iowr(0xAE, unsafe.Sizeof(modeFbCmd{}))
	ioPageFlip     = iowr(0xB0, unsafe.Sizeof(modePageFlip{}))
	ioCreateDumb   = iowr(0xB2, unsafe.Sizeof(modeCreateDumb{}))
	ioMapDumb      = iowr(0xB3, unsafe.Sizeof(modeMapDumb{}))
)

func init() {
	// Sizes from the kernel headers; a mismatch means a wrong ioctl number.
	for name, got := range map[string]uintptr{
		"card_res 64": unsafe.Sizeof(modeCardRes{}) - 64, "modeinfo 68": unsafe.Sizeof(modeInfo{}) - 68,
		"get_connector 80": unsafe.Sizeof(modeGetConnector{}) - 80, "crtc 104": unsafe.Sizeof(modeCrtc{}) - 104,
		"create_dumb 32": unsafe.Sizeof(modeCreateDumb{}) - 32, "map_dumb 16": unsafe.Sizeof(modeMapDumb{}) - 16,
		"fb_cmd 28": unsafe.Sizeof(modeFbCmd{}) - 28, "page_flip 24": unsafe.Sizeof(modePageFlip{}) - 24,
	} {
		if got != 0 {
			panic("struct size mismatch: " + name)
		}
	}
}

// Display is one connected screen with a CPU-drawable framebuffer.
type buffer struct {
	fbID uint32
	pix  []byte // XRGB8888 little-endian: B,G,R,X per pixel (write-combined: never read it)
}

// Display is one connected screen with two scanout buffers (double buffering)
// and a Shadow copy in normal RAM where all drawing happens.
type Display struct {
	f              *os.File
	W, H, Pitch    int
	Shadow         []byte
	Mode           modeInfo
	crtcID, connID uint32
	bufs           [2]buffer
	front          int // index of the buffer on screen
	prevDamage     []image.Rectangle
	saved          modeCrtc
}

func OpenDisplay() (*Display, error) {
	for _, path := range []string{"/dev/dri/card0", "/dev/dri/card1", "/dev/dri/card2"} {
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			continue
		}
		d, err := setup(f)
		if err == nil {
			fmt.Printf("display: %s %dx%d @%dHz (%s)\n", path, d.W, d.H, d.Mode.vrefresh, cstr(d.Mode.name[:]))
			return d, nil
		}
		fmt.Printf("%s: %v\n", path, err)
		f.Close()
	}
	return nil, fmt.Errorf("no usable display")
}

func setup(f *os.File) (*Display, error) {
	fd := f.Fd()
	var res modeCardRes
	if err := ioctl(fd, ioGetResources, unsafe.Pointer(&res)); err != nil {
		return nil, fmt.Errorf("GETRESOURCES: %w", err)
	}
	if res.countConnectors == 0 || res.countCrtcs == 0 {
		return nil, fmt.Errorf("no connectors (not a display device)")
	}
	conns := make([]uint32, res.countConnectors)
	crtcs := make([]uint32, res.countCrtcs)
	encs := make([]uint32, res.countEncoders+1)
	fbs := make([]uint32, res.countFbs+1)
	res.connectorIDPtr = uint64(uintptr(unsafe.Pointer(&conns[0])))
	res.crtcIDPtr = uint64(uintptr(unsafe.Pointer(&crtcs[0])))
	res.encoderIDPtr = uint64(uintptr(unsafe.Pointer(&encs[0])))
	res.fbIDPtr = uint64(uintptr(unsafe.Pointer(&fbs[0])))
	if err := ioctl(fd, ioGetResources, unsafe.Pointer(&res)); err != nil {
		return nil, fmt.Errorf("GETRESOURCES 2: %w", err)
	}

	for _, cid := range conns {
		var c modeGetConnector
		c.connectorID = cid
		if err := ioctl(fd, ioGetConnector, unsafe.Pointer(&c)); err != nil {
			continue
		}
		if c.connection != 1 || c.countModes == 0 { // 1 = connected
			continue
		}
		modes := make([]modeInfo, c.countModes)
		encIDs := make([]uint32, c.countEncoders+1)
		props := make([]uint32, c.countProps+1)
		vals := make([]uint64, c.countProps+1)
		c.modesPtr = uint64(uintptr(unsafe.Pointer(&modes[0])))
		c.encodersPtr = uint64(uintptr(unsafe.Pointer(&encIDs[0])))
		c.propsPtr = uint64(uintptr(unsafe.Pointer(&props[0])))
		c.propValuesPtr = uint64(uintptr(unsafe.Pointer(&vals[0])))
		if err := ioctl(fd, ioGetConnector, unsafe.Pointer(&c)); err != nil {
			continue
		}
		mode := modes[0] // first mode is the preferred one
		// Which CRTC drives this connector: current encoder's, else first possible.
		var crtcID uint32
		e := modeGetEncoder{encoderID: c.encoderID}
		if c.encoderID != 0 && ioctl(fd, ioGetEncoder, unsafe.Pointer(&e)) == nil && e.crtcID != 0 {
			crtcID = e.crtcID
		} else {
			for _, eid := range encIDs[:c.countEncoders] {
				e = modeGetEncoder{encoderID: eid}
				if ioctl(fd, ioGetEncoder, unsafe.Pointer(&e)) != nil {
					continue
				}
				for i, cr := range crtcs {
					if e.possibleCrtcs&(1<<i) != 0 {
						crtcID = cr
						break
					}
				}
				if crtcID != 0 {
					break
				}
			}
		}
		if crtcID == 0 {
			continue
		}
		d := &Display{f: f, Mode: mode, crtcID: crtcID, connID: cid,
			W: int(mode.hdisplay), H: int(mode.vdisplay)}
		d.saved.crtcID = crtcID
		ioctl(fd, ioGetCrtc, unsafe.Pointer(&d.saved))
		for i := range d.bufs {
			if err := d.makeFB(&d.bufs[i]); err != nil {
				return nil, err
			}
		}
		d.Shadow = make([]byte, d.Pitch*d.H)
		return d, nil
	}
	return nil, fmt.Errorf("no connected connector")
}

func (d *Display) makeFB(b *buffer) error {
	fd := d.f.Fd()
	cd := modeCreateDumb{width: uint32(d.W), height: uint32(d.H), bpp: 32}
	if err := ioctl(fd, ioCreateDumb, unsafe.Pointer(&cd)); err != nil {
		return fmt.Errorf("CREATE_DUMB: %w", err)
	}
	fb := modeFbCmd{width: cd.width, height: cd.height, pitch: cd.pitch, bpp: 32, depth: 24, handle: cd.handle}
	if err := ioctl(fd, ioAddFB, unsafe.Pointer(&fb)); err != nil {
		return fmt.Errorf("ADDFB: %w", err)
	}
	md := modeMapDumb{handle: cd.handle}
	if err := ioctl(fd, ioMapDumb, unsafe.Pointer(&md)); err != nil {
		return fmt.Errorf("MAP_DUMB: %w", err)
	}
	pix, err := syscall.Mmap(int(fd), int64(md.offset), int(cd.size), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return fmt.Errorf("mmap: %w", err)
	}
	b.pix, b.fbID, d.Pitch = pix, fb.fbID, int(cd.pitch)
	return nil
}

// Show copies the Shadow into both buffers and puts buffer 0 on screen
// (needs DRM master: run as root, no other compositor).
func (d *Display) Show() error {
	for i := range d.bufs {
		copy(d.bufs[i].pix, d.Shadow)
	}
	d.front = 0
	conn := d.connID
	c := modeCrtc{crtcID: d.crtcID, fbID: d.bufs[0].fbID, countConnectors: 1,
		setConnectorsPtr: uint64(uintptr(unsafe.Pointer(&conn))), modeValid: 1, mode: d.Mode}
	return ioctl(d.f.Fd(), ioSetCrtc, unsafe.Pointer(&c))
}

// Flip copies the changed areas into the hidden buffer and asks the kernel to show it
// at the next vblank. The back buffer is two frames old, so it also gets the previous
// frame's damage. Completion arrives as an event: see ReadFlips.
func (d *Display) Flip(damage []image.Rectangle) error {
	back := 1 - d.front
	dst := d.bufs[back].pix
	for _, r := range append(damage, d.prevDamage...) {
		r = r.Intersect(image.Rect(0, 0, d.W, d.H))
		for y := r.Min.Y; y < r.Max.Y; y++ {
			o := y*d.Pitch + r.Min.X*4
			copy(dst[o:o+r.Dx()*4], d.Shadow[o:o+r.Dx()*4])
		}
	}
	pf := modePageFlip{crtcID: d.crtcID, fbID: d.bufs[back].fbID, flags: pageFlipEvent}
	if err := ioctl(d.f.Fd(), ioPageFlip, unsafe.Pointer(&pf)); err != nil {
		return fmt.Errorf("PAGE_FLIP: %w", err)
	}
	d.prevDamage = append(d.prevDamage[:0], damage...)
	d.front = back
	return nil
}

// ReadFlips sends the time each flip reached the screen (vblank timestamp, CLOCK_MONOTONIC).
func (d *Display) ReadFlips(out chan<- time.Time) {
	buf := make([]byte, 1024)
	for {
		n, err := d.f.Read(buf)
		if err != nil {
			fmt.Fprintln(os.Stderr, "drm read:", err)
			return
		}
		for off := 0; off+8 <= n; {
			typ := binary.LittleEndian.Uint32(buf[off:])
			length := int(binary.LittleEndian.Uint32(buf[off+4:]))
			if typ == eventFlipComplete && length >= 32 {
				sec := binary.LittleEndian.Uint32(buf[off+16:])
				usec := binary.LittleEndian.Uint32(buf[off+20:])
				out <- time.Unix(int64(sec), int64(usec)*1000)
			}
			if length <= 0 {
				break
			}
			off += length
		}
	}
}

// Restore gives the screen back to whatever showed before (the text console).
func (d *Display) Restore() {
	conn := d.connID
	s := d.saved
	s.countConnectors = 1
	s.setConnectorsPtr = uint64(uintptr(unsafe.Pointer(&conn)))
	ioctl(d.f.Fd(), ioSetCrtc, unsafe.Pointer(&s))
}

func cstr(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}
