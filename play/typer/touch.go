package main

// Raw multitouch from evdev (/dev/input/eventN), protocol B (slots).

import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	evSyn = 0x00
	evAbs = 0x03

	absMTSlot       = 0x2f
	absMTPositionX  = 0x35
	absMTPositionY  = 0x36
	absMTTrackingID = 0x39
)

type absInfo struct{ value, min, max, fuzz, flat, res int32 }

// Touch is one finger state change, in screen pixels.
type Touch struct {
	Slot       int
	Down       bool // false = finger lifted
	X, Y       int
	RawX, RawY int
	When       time.Time // kernel timestamp (CLOCK_MONOTONIC)
}

type TouchDev struct {
	f          *os.File
	xMin, xMax int32
	yMin, yMax int32
	scrW, scrH int
	slot       int
	slots      [10]struct {
		id, x, y int32
		dirty    bool
	}
}

func findTouch() (string, error) {
	for i := 0; i < 16; i++ {
		b, err := os.ReadFile(fmt.Sprintf("/sys/class/input/event%d/device/name", i))
		if err == nil && strings.Contains(strings.ToLower(string(b)), "touch") {
			return fmt.Sprintf("/dev/input/event%d", i), nil
		}
	}
	return "", fmt.Errorf("no touchscreen found")
}

func OpenTouch(scrW, scrH int) (*TouchDev, error) {
	path, err := findTouch()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	t := &TouchDev{f: f, scrW: scrW, scrH: scrH}
	// EVIOCSCLOCKID = _IOW('E', 0xa0, int): timestamps on CLOCK_MONOTONIC, comparable with monoNow().
	clk := int32(1)
	if err := ioctl(f.Fd(), 1<<30|4<<16|'E'<<8|0xa0, unsafe.Pointer(&clk)); err != nil {
		fmt.Println("warning: EVIOCSCLOCKID:", err)
	}
	for _, a := range []struct {
		code     uintptr
		min, max *int32
	}{{absMTPositionX, &t.xMin, &t.xMax}, {absMTPositionY, &t.yMin, &t.yMax}} {
		var ai absInfo
		// EVIOCGABS(code) = _IOR('E', 0x40+code, struct input_absinfo /*24*/)
		if err := ioctl(f.Fd(), 2<<30|24<<16|'E'<<8|(0x40+a.code), unsafe.Pointer(&ai)); err != nil {
			return nil, fmt.Errorf("EVIOCGABS: %w", err)
		}
		*a.min, *a.max = ai.min, ai.max
	}
	for i := range t.slots {
		t.slots[i].id = -1
	}
	fmt.Printf("touch: %s x %d..%d y %d..%d\n", path, t.xMin, t.xMax, t.yMin, t.yMax)
	return t, nil
}

func monoNow() time.Time {
	var ts syscall.Timespec
	syscall.Syscall(syscall.SYS_CLOCK_GETTIME, 1, uintptr(unsafe.Pointer(&ts)), 0)
	return time.Unix(ts.Sec, ts.Nsec)
}

// Read blocks until at least one finger changed, and returns the changes.
func (t *TouchDev) Read() ([]Touch, error) {
	buf := make([]byte, 24*64) // struct input_event on 64-bit = 24 bytes
	var out []Touch
	for {
		n, err := t.f.Read(buf)
		if err != nil {
			return nil, err
		}
		for off := 0; off+24 <= n; off += 24 {
			e := buf[off : off+24]
			sec := int64(binary.LittleEndian.Uint64(e[0:]))
			usec := int64(binary.LittleEndian.Uint64(e[8:]))
			typ := binary.LittleEndian.Uint16(e[16:])
			code := binary.LittleEndian.Uint16(e[18:])
			val := int32(binary.LittleEndian.Uint32(e[20:]))
			s := &t.slots[t.slot]
			switch {
			case typ == evAbs && code == absMTSlot:
				if val >= 0 && int(val) < len(t.slots) {
					t.slot = int(val)
				}
			case typ == evAbs && code == absMTTrackingID:
				s.id, s.dirty = val, true
			case typ == evAbs && code == absMTPositionX:
				s.x, s.dirty = val, true
			case typ == evAbs && code == absMTPositionY:
				s.y, s.dirty = val, true
			case typ == evSyn && code == 0: // SYN_REPORT ends one frame
				when := time.Unix(sec, usec*1000)
				for i := range t.slots {
					sl := &t.slots[i]
					if !sl.dirty {
						continue
					}
					sl.dirty = false
					out = append(out, Touch{Slot: i, Down: sl.id >= 0,
						X: scale(sl.x, t.xMin, t.xMax, t.scrW), Y: scale(sl.y, t.yMin, t.yMax, t.scrH),
						RawX: int(sl.x), RawY: int(sl.y), When: when})
				}
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
}

func scale(v, min, max int32, size int) int {
	if max <= min {
		return int(v)
	}
	return int(int64(v-min) * int64(size-1) / int64(max-min))
}
