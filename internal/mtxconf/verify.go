package mtxconf

import (
	"fmt"
	"math"
	"reflect"
)

// CameraMatches compares camera settings with the effective path
// configuration reported by the MediaMTX API (/v3/config/paths/get/cam).
func CameraMatches(c Camera, apiConf map[string]any) error {
	v := reflect.ValueOf(c)
	for _, f := range camFields {
		got, ok := apiConf[f.key]
		if !ok {
			return fmt.Errorf("%s missing from API response", f.key)
		}
		fv := v.Field(f.index)
		switch f.kind {
		case reflect.Int:
			g, ok := got.(float64)
			if !ok || int64(math.Round(g)) != fv.Int() {
				return fmt.Errorf("%s: API reports %v, want %d", f.key, got, fv.Int())
			}
		case reflect.Float64:
			g, ok := got.(float64)
			if !ok || math.Abs(g-fv.Float()) > 1e-9 {
				return fmt.Errorf("%s: API reports %v, want %g", f.key, got, fv.Float())
			}
		case reflect.Bool:
			if g, ok := got.(bool); !ok || g != fv.Bool() {
				return fmt.Errorf("%s: API reports %v, want %v", f.key, got, fv.Bool())
			}
		case reflect.String:
			if g, ok := got.(string); !ok || g != fv.String() {
				return fmt.Errorf("%s: API reports %v, want %q", f.key, got, fv.String())
			}
		}
	}
	return nil
}
