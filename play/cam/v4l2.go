package main

// Minimal V4L2 capture by hand (multi-planar API, mmap buffers) + sensor controls.
// Struct layouts follow include/uapi/linux/videodev2.h for 64-bit; built as byte buffers
// with explicit offsets so Go's struct padding can't get in the way.

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func vioc(nr, size uintptr) uintptr { return 3<<30 | size<<16 | 'V'<<8 | nr } // _IOWR('V', nr, size)
func viow(nr, size uintptr) uintptr { return 1<<30 | size<<16 | 'V'<<8 | nr } // _IOW

var (
	vidiocSFmt      = vioc(5, 208) // struct v4l2_format
	vidiocReqbufs   = vioc(8, 20)  // struct v4l2_requestbuffers
	vidiocQuerybuf  = vioc(9, 88)  // struct v4l2_buffer
	vidiocQbuf      = vioc(15, 88) //
	vidiocDqbuf     = vioc(17, 88) //
	vidiocStreamon  = viow(18, 4)  // int
	vidiocStreamoff = viow(19, 4)  //
	vidiocSCtrl     = vioc(28, 8)  // struct v4l2_control
	vidiocQueryctrl = vioc(36, 68) // struct v4l2_queryctrl
)

const (
	bufTypeCaptureMPlane = 9
	memoryMmap           = 1
	fourccXR24           = 'X' | 'R'<<8 | '2'<<16 | '4'<<24

	cidExposure     = 0x00980911
	cidAnalogueGain = 0x009e0903
	cidDigitalGain  = 0x009f0905
	cidVBlank       = 0x009e0901
)

// CamConfig describes one camera's pipeline (from media-ctl -p on this phone).
type CamConfig struct {
	Name         string
	Media        string // /dev/mediaN
	Sensor       string // media entity name
	SensorSubdev string // /dev/v4l-subdevN of the sensor (for controls)
	Video        string // selfpath capture node
	SW, SH       int    // sensor mode
	Rotate       int    // degrees clockwise to make the picture upright on the portrait screen
	Mirror       bool
}

var cameras = map[string]CamConfig{
	"front": {"front", "/dev/media0", "ov8858 1-0036", "/dev/v4l-subdev4", "/dev/video1", 1632, 1224, 270, true},
	"rear":  {"rear", "/dev/media1", "imx258 1-001a", "/dev/v4l-subdev9", "/dev/video5", 2104, 1560, 90, false},
}

type Frame struct {
	Index int
	When  time.Time // driver timestamp (CLOCK_MONOTONIC)
	Seq   uint32
}

type Camera struct {
	cfg    CamConfig
	f      *os.File
	sensor *os.File
	W, H   int
	Stride int
	bufs   [][]byte
}

// checkName makes sure a hard-coded device node is what we think it is.
func checkName(dev, want string) error {
	b, err := os.ReadFile("/sys/class/video4linux/" + strings.TrimPrefix(dev, "/dev/") + "/name")
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(b)); !strings.HasPrefix(got, want) {
		return fmt.Errorf("%s is %q, expected %q (device numbering changed?)", dev, got, want)
	}
	return nil
}

// wire sets the format on every pad from the sensor to the selfpath resizer output.
func wire(c CamConfig, outW, outH int) error {
	sz := fmt.Sprintf("%dx%d", c.SW, c.SH)
	for _, v := range []string{
		fmt.Sprintf(`"%s":0 [fmt:SBGGR10_1X10/%s]`, c.Sensor, sz),
		fmt.Sprintf(`"rkisp1_csi":0 [fmt:SBGGR10_1X10/%s]`, sz),
		fmt.Sprintf(`"rkisp1_isp":0 [fmt:SBGGR10_1X10/%s crop:(0,0)/%s]`, sz, sz),
		fmt.Sprintf(`"rkisp1_isp":2 [fmt:YUYV8_2X8/%s crop:(0,0)/%s]`, sz, sz),
		fmt.Sprintf(`"rkisp1_resizer_selfpath":0 [fmt:YUYV8_2X8/%s crop:(0,0)/%s]`, sz, sz),
		fmt.Sprintf(`"rkisp1_resizer_selfpath":1 [fmt:YUYV8_2X8/%dx%d]`, outW, outH),
	} {
		if out, err := exec.Command("media-ctl", "-d", c.Media, "-V", v).CombinedOutput(); err != nil {
			return fmt.Errorf("media-ctl %s: %v %s", v, err, out)
		}
	}
	return nil
}

func OpenCamera(c CamConfig, outW, outH int) (*Camera, error) {
	if err := checkName(c.Video, "rkisp1_selfpath"); err != nil {
		return nil, err
	}
	if err := checkName(c.SensorSubdev, strings.Fields(c.Sensor)[0]); err != nil {
		return nil, err
	}
	if err := wire(c, outW, outH); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(c.Video, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	sensor, err := os.OpenFile(c.SensorSubdev, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	cam := &Camera{cfg: c, f: f, sensor: sensor}

	// VIDIOC_S_FMT: struct v4l2_format { u32 type; (pad) union { v4l2_pix_format_mplane ... } at 8 }
	var fm [208]byte
	le := binary.LittleEndian
	le.PutUint32(fm[0:], bufTypeCaptureMPlane)
	le.PutUint32(fm[8:], uint32(outW))
	le.PutUint32(fm[12:], uint32(outH))
	le.PutUint32(fm[16:], fourccXR24)
	le.PutUint32(fm[20:], 1) // V4L2_FIELD_NONE
	fm[8+180] = 1            // num_planes
	if err := ioctl(f.Fd(), vidiocSFmt, unsafe.Pointer(&fm[0])); err != nil {
		return nil, fmt.Errorf("S_FMT: %w", err)
	}
	cam.W, cam.H = int(le.Uint32(fm[8:])), int(le.Uint32(fm[12:]))
	cam.Stride = int(le.Uint32(fm[8+20+4:])) // plane_fmt[0].bytesperline
	if le.Uint32(fm[16:]) != fourccXR24 {
		return nil, fmt.Errorf("driver refused XR24")
	}

	// VIDIOC_REQBUFS: 4 buffers, mmap
	var rb [20]byte
	le.PutUint32(rb[0:], 4)
	le.PutUint32(rb[4:], bufTypeCaptureMPlane)
	le.PutUint32(rb[8:], memoryMmap)
	if err := ioctl(f.Fd(), vidiocReqbufs, unsafe.Pointer(&rb[0])); err != nil {
		return nil, fmt.Errorf("REQBUFS: %w", err)
	}
	n := int(le.Uint32(rb[0:]))
	for i := 0; i < n; i++ {
		var plane [64]byte
		b := newBuf(i, &plane)
		if err := ioctl(f.Fd(), vidiocQuerybuf, unsafe.Pointer(&b[0])); err != nil {
			return nil, fmt.Errorf("QUERYBUF: %w", err)
		}
		length := int(le.Uint32(plane[4:]))
		offset := int64(le.Uint32(plane[8:]))
		m, err := syscall.Mmap(int(f.Fd()), offset, length, syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
		if err != nil {
			return nil, fmt.Errorf("mmap: %w", err)
		}
		cam.bufs = append(cam.bufs, m)
	}
	fmt.Printf("camera %s: %dx%d stride %d, %d buffers, sensor %dx%d\n", c.Name, cam.W, cam.H, cam.Stride, n, c.SW, c.SH)
	return cam, nil
}

// newBuf builds a struct v4l2_buffer for the mplane API pointing at one struct v4l2_plane.
func newBuf(index int, plane *[64]byte) [88]byte {
	var b [88]byte
	le := binary.LittleEndian
	le.PutUint32(b[0:], uint32(index))
	le.PutUint32(b[4:], bufTypeCaptureMPlane)
	le.PutUint32(b[60:], memoryMmap)
	le.PutUint64(b[64:], uint64(uintptr(unsafe.Pointer(&plane[0])))) // m.planes
	le.PutUint32(b[72:], 1)                                          // length = number of planes
	return b
}

func (c *Camera) Queue(i int) error {
	var plane [64]byte
	b := newBuf(i, &plane)
	return ioctl(c.f.Fd(), vidiocQbuf, unsafe.Pointer(&b[0]))
}

func (c *Camera) Start() error {
	for i := range c.bufs {
		if err := c.Queue(i); err != nil {
			return fmt.Errorf("QBUF: %w", err)
		}
	}
	t := int32(bufTypeCaptureMPlane)
	return ioctl(c.f.Fd(), vidiocStreamon, unsafe.Pointer(&t))
}

func (c *Camera) Stop() {
	t := int32(bufTypeCaptureMPlane)
	ioctl(c.f.Fd(), vidiocStreamoff, unsafe.Pointer(&t))
}

// Next blocks until the driver hands us a filled buffer.
func (c *Camera) Next() (Frame, error) {
	var plane [64]byte
	b := newBuf(0, &plane)
	if err := ioctl(c.f.Fd(), vidiocDqbuf, unsafe.Pointer(&b[0])); err != nil {
		return Frame{}, err
	}
	le := binary.LittleEndian
	sec, usec := int64(le.Uint64(b[24:])), int64(le.Uint64(b[32:]))
	return Frame{Index: int(le.Uint32(b[0:])), When: time.Unix(sec, usec*1000), Seq: le.Uint32(b[56:])}, nil
}

// Control range from the sensor driver (VIDIOC_QUERYCTRL).
func (c *Camera) CtrlRange(id uint32) (min, max, def int32, err error) {
	var q [68]byte
	binary.LittleEndian.PutUint32(q[0:], id)
	if err = ioctl(c.sensor.Fd(), vidiocQueryctrl, unsafe.Pointer(&q[0])); err != nil {
		return
	}
	le := binary.LittleEndian
	return int32(le.Uint32(q[40:])), int32(le.Uint32(q[44:])), int32(le.Uint32(q[52:])), nil
}

func (c *Camera) SetCtrl(id uint32, v int32) error {
	var q [8]byte
	binary.LittleEndian.PutUint32(q[0:], id)
	binary.LittleEndian.PutUint32(q[4:], uint32(v))
	return ioctl(c.sensor.Fd(), vidiocSCtrl, unsafe.Pointer(&q[0]))
}
