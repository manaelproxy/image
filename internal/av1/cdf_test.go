// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package av1

import (
	"reflect"
	"testing"
)

// TestCDFsEach checks that cdfs.each visits every CDF that cdfs holds,
// so that loadCDFs sets the count of each to 0: it marks every value of
// the CDFs it visits and checks, walking the struct, that none is left
// unmarked.
func TestCDFsEach(t *testing.T) {
	c := new(cdfs)
	n := 0
	c.each(func(cdf []uint16) {
		for i := range cdf {
			cdf[i] = 0xbeef
		}
		n++
	})
	var walk func(v reflect.Value, path string)
	unmarked := 0
	walk = func(v reflect.Value, path string) {
		switch v.Kind() {
		case reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i), path+"."+v.Type().Field(i).Name)
			}
		case reflect.Array:
			for i := range v.Len() {
				walk(v.Index(i), path)
			}
		case reflect.Uint16:
			if v.Uint() != 0xbeef {
				if unmarked == 0 {
					t.Errorf("each leaves out a value of %s", path)
				}
				unmarked++
			}
		default:
			t.Fatalf("%s is a %s, not a CDF", path, v.Kind())
		}
	}
	walk(reflect.ValueOf(c).Elem(), "cdfs")
	if unmarked > 0 {
		t.Errorf("%d values left out of the %d CDFs visited", unmarked, n)
	}
}

// TestLoadCDFs checks that loadCDFs copies the CDFs it loads with the
// count of each set to 0, and leaves them as they are.
func TestLoadCDFs(t *testing.T) {
	saved := newDefaultCDFs(testBaseQIdx)
	saved.each(func(cdf []uint16) { cdf[len(cdf)-1] = 32 })
	saved.skip[1][0] = 1234
	want := *saved
	got := loadCDFs(saved)
	if *saved != want {
		t.Error("loadCDFs changed the CDFs it loads")
	}
	if got.skip[1][0] != 1234 {
		t.Errorf("skip[ 1 ][ 0 ] loaded as %d, want 1234", got.skip[1][0])
	}
	got.each(func(cdf []uint16) {
		if cdf[len(cdf)-1] != 0 {
			t.Fatalf("CDF %v loaded with a count", cdf)
		}
	})
}
