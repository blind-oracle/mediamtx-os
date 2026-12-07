package mtxconf

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// Camera holds the rpiCamera settings managed by the web UI. Field tags map
// them to MediaMTX keys; defaults match MediaMTX's own.
type Camera struct {
	Width        int     `json:"width" mtx:"rpiCameraWidth"`
	Height       int     `json:"height" mtx:"rpiCameraHeight"`
	FPS          float64 `json:"fps" mtx:"rpiCameraFPS"`
	Codec        string  `json:"codec" mtx:"rpiCameraCodec"`
	Bitrate      int     `json:"bitrate" mtx:"rpiCameraBitrate"`
	IDRPeriod    int     `json:"idrPeriod" mtx:"rpiCameraIDRPeriod"`
	H264Profile  string  `json:"h264Profile" mtx:"rpiCameraH264Profile"`
	H264Level    string  `json:"h264Level" mtx:"rpiCameraH264Level"`
	MJPEGQuality int     `json:"mjpegQuality" mtx:"rpiCameraMJPEGQuality"`

	HFlip bool `json:"hflip" mtx:"rpiCameraHFlip"`
	VFlip bool `json:"vflip" mtx:"rpiCameraVFlip"`

	Brightness float64 `json:"brightness" mtx:"rpiCameraBrightness"`
	Contrast   float64 `json:"contrast" mtx:"rpiCameraContrast"`
	Saturation float64 `json:"saturation" mtx:"rpiCameraSaturation"`
	Sharpness  float64 `json:"sharpness" mtx:"rpiCameraSharpness"`
	Exposure   string  `json:"exposure" mtx:"rpiCameraExposure"`
	AWB        string  `json:"awb" mtx:"rpiCameraAWB"`
	Metering   string  `json:"metering" mtx:"rpiCameraMetering"`
	Denoise    string  `json:"denoise" mtx:"rpiCameraDenoise"`
	EV         float64 `json:"ev" mtx:"rpiCameraEV"`
	Shutter    int     `json:"shutter" mtx:"rpiCameraShutter"`
	Gain       float64 `json:"gain" mtx:"rpiCameraGain"`
	HDR        bool    `json:"hdr" mtx:"rpiCameraHDR"`

	AfMode       string  `json:"afMode" mtx:"rpiCameraAfMode"`
	AfRange      string  `json:"afRange" mtx:"rpiCameraAfRange"`
	AfSpeed      string  `json:"afSpeed" mtx:"rpiCameraAfSpeed"`
	LensPosition float64 `json:"lensPosition" mtx:"rpiCameraLensPosition"`

	FlickerPeriod     int    `json:"flickerPeriod" mtx:"rpiCameraFlickerPeriod"`
	TextOverlayEnable bool   `json:"textOverlayEnable" mtx:"rpiCameraTextOverlayEnable"`
	TextOverlay       string `json:"textOverlay" mtx:"rpiCameraTextOverlay"`
}

// DefaultCamera returns MediaMTX's defaults.
func DefaultCamera() Camera {
	return Camera{
		Width: 1920, Height: 1080, FPS: 30, Codec: "auto", Bitrate: 5000000, IDRPeriod: 60,
		H264Profile: "auto", H264Level: "4.1", MJPEGQuality: 60,
		Contrast: 1, Saturation: 1, Sharpness: 1,
		Exposure: "normal", AWB: "auto", Metering: "centre", Denoise: "off",
		AfMode: "continuous", AfRange: "normal", AfSpeed: "normal",
		TextOverlay: "%Y-%m-%d %H:%M:%S - MediaMTX",
	}
}

type camField struct {
	key   string
	index int
	kind  reflect.Kind
}

var camFields = func() []camField {
	t := reflect.TypeFor[Camera]()
	var out []camField
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if k := f.Tag.Get("mtx"); k != "" {
			out = append(out, camField{key: k, index: i, kind: f.Type.Kind()})
		}
	}
	return out
}()

// CameraKeys lists the MediaMTX keys managed through Camera.
func CameraKeys() []string {
	out := make([]string, len(camFields))
	for i, f := range camFields {
		out[i] = f.key
	}
	return out
}

// Camera reads the camera settings of paths.<name>; missing keys take
// MediaMTX's defaults.
func (d *Doc) Camera(name string) (Camera, error) {
	c := DefaultCamera()
	p := d.pathNode(name, false)
	if p == nil {
		return c, nil
	}
	v := reflect.ValueOf(&c).Elem()
	for _, f := range camFields {
		n := mapGet(p, f.key)
		if n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
			continue
		}
		fv := v.Field(f.index)
		switch f.kind {
		case reflect.Int:
			x, err := strconv.ParseFloat(n.Value, 64)
			if err != nil {
				return c, fmt.Errorf("%s: %q is not a number", f.key, n.Value)
			}
			fv.SetInt(int64(x))
		case reflect.Float64:
			x, err := strconv.ParseFloat(n.Value, 64)
			if err != nil {
				return c, fmt.Errorf("%s: %q is not a number", f.key, n.Value)
			}
			fv.SetFloat(x)
		case reflect.Bool:
			var b bool
			if err := n.Decode(&b); err != nil {
				return c, fmt.Errorf("%s: %q is not a boolean", f.key, n.Value)
			}
			fv.SetBool(b)
		case reflect.String:
			fv.SetString(n.Value)
		}
	}
	return c, nil
}

// SetCamera writes every managed camera key into paths.<name>, creating the
// path with source rpiCamera if needed. Other keys of the path are kept.
func (d *Doc) SetCamera(name string, c Camera) {
	p := d.pathNode(name, true)
	if mapGet(p, "source") == nil {
		mapSet(p, "source", plainNode("!!str", "rpiCamera"))
	}
	v := reflect.ValueOf(c)
	for _, f := range camFields {
		fv := v.Field(f.index)
		var n *yaml.Node
		switch f.kind {
		case reflect.Int:
			n = plainNode("!!int", strconv.FormatInt(fv.Int(), 10))
		case reflect.Float64:
			n = plainNode("!!float", formatFloat(fv.Float()))
		case reflect.Bool:
			n = plainNode("!!bool", strconv.FormatBool(fv.Bool()))
		case reflect.String:
			// Always quoted: "off" and "4.1" must stay strings.
			n = strNode(fv.String())
		}
		mapSet(p, f.key, n)
	}
}

func formatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func oneOf(field, v string, allowed ...string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s must be one of %s (got %q)", field, strings.Join(allowed, ", "), v)
}

func inRange(field string, v, lo, hi float64) error {
	if math.IsNaN(v) || v < lo || v > hi {
		return fmt.Errorf("%s must be between %g and %g (got %g)", field, lo, hi, v)
	}
	return nil
}

// HasHardwareH264 reports whether a SoC has the H.264 hardware encoder
// (every Raspberry Pi before the Pi 5).
func HasHardwareH264(soc string) bool { return soc != "bcm2712" }

// Validate checks the settings against MediaMTX's and the hardware's limits.
// soc is the board's SoC (e.g. "bcm2711"); empty skips hardware checks.
func (c Camera) Validate(soc string) error {
	var errs []string
	add := func(err error) {
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	add(inRange("width", float64(c.Width), 64, 4608))
	add(inRange("height", float64(c.Height), 64, 3496))
	if c.Width%2 != 0 || c.Height%2 != 0 {
		add(fmt.Errorf("width and height must be even numbers"))
	}
	add(inRange("fps", c.FPS, 1, 120))
	add(oneOf("codec", c.Codec, "auto", "hardwareH264", "softwareH264", "mjpeg"))
	if c.Codec == "hardwareH264" && soc != "" && !HasHardwareH264(soc) {
		add(fmt.Errorf("this board (Raspberry Pi 5) has no hardware H.264 encoder; use auto or softwareH264"))
	}
	if c.Codec == "mjpeg" && (c.Width >= 2048 || c.Height >= 2048 || c.Width%8 != 0 || c.Height%8 != 0) {
		add(fmt.Errorf("with MJPEG, width and height must be multiples of 8 and below 2048"))
	}
	if c.Codec != "mjpeg" && (c.Width > 1920 || c.Height > 1920) && c.Codec != "softwareH264" && (soc == "" || HasHardwareH264(soc)) {
		add(fmt.Errorf("the hardware H.264 encoder supports at most 1920 pixels per side (use softwareH264 or MJPEG for larger)"))
	}
	add(inRange("bitrate", float64(c.Bitrate), 100_000, 25_000_000))
	add(inRange("IDR period", float64(c.IDRPeriod), 1, 600))
	add(oneOf("H.264 profile", c.H264Profile, "auto", "baseline", "main", "high"))
	add(oneOf("H.264 level", c.H264Level, "4.0", "4.1", "4.2"))
	add(inRange("MJPEG quality", float64(c.MJPEGQuality), 1, 100))
	add(inRange("brightness", c.Brightness, -1, 1))
	add(inRange("contrast", c.Contrast, 0, 16))
	add(inRange("saturation", c.Saturation, 0, 16))
	add(inRange("sharpness", c.Sharpness, 0, 16))
	add(oneOf("exposure", c.Exposure, "normal", "short", "long"))
	add(oneOf("white balance", c.AWB, "auto", "incandescent", "tungsten", "fluorescent", "indoor", "daylight", "cloudy"))
	add(oneOf("metering", c.Metering, "centre", "spot", "matrix"))
	add(oneOf("denoise", c.Denoise, "off", "cdn_off", "cdn_fast", "cdn_hq"))
	add(inRange("EV", c.EV, -10, 10))
	add(inRange("shutter", float64(c.Shutter), 0, 200_000_000))
	add(inRange("gain", c.Gain, 0, 64))
	add(oneOf("autofocus mode", c.AfMode, "auto", "manual", "continuous"))
	add(oneOf("autofocus range", c.AfRange, "normal", "macro", "full"))
	add(oneOf("autofocus speed", c.AfSpeed, "normal", "fast"))
	add(inRange("lens position", c.LensPosition, 0, 32))
	add(inRange("flicker period", float64(c.FlickerPeriod), 0, 1_000_000))
	if len([]rune(c.TextOverlay)) > 128 {
		add(fmt.Errorf("text overlay is limited to 128 characters"))
	}
	for _, r := range c.TextOverlay {
		if unicode.IsControl(r) {
			add(fmt.Errorf("text overlay must not contain control characters"))
			break
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// Rotation returns 0 or 180 from the flip flags (180 = both flips).
func (c Camera) Rotation() int {
	if c.HFlip && c.VFlip {
		return 180
	}
	return 0
}

// SetRotation sets 0 or 180 degrees via the flip flags.
func (c *Camera) SetRotation(deg int) error {
	switch deg {
	case 0:
		c.HFlip, c.VFlip = false, false
	case 180:
		c.HFlip, c.VFlip = true, true
	default:
		return fmt.Errorf("rotation must be 0 or 180 (got %d)", deg)
	}
	return nil
}
