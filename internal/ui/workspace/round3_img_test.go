package workspace

import (
	"image"
	"testing"
	"time"
)

func TestR3SupersededPreviewDecodeIsDroppedAndDecodesDoNotOverlap(t *testing.T) {
	first := []byte(testPNGBase64(t, 40, 30, false))
	second := []byte(testPNGBase64(t, 20, 12, false))

	if res, ok := decodePreviewImageWhile(first, func() bool { return true }); ok || res.img != nil {
		t.Errorf("a decode that is already superseded still produced an image")
	}
	calls := 0
	if res, ok := decodePreviewImageWhile(first, func() bool { calls++; return calls > 1 }); ok || res.img != nil {
		t.Errorf("a decode superseded after the size check still produced an image")
	}

	var p imagePreview
	p.reset()
	p.decoder.gate.Lock()
	p.Start(first, 1, nil)
	p.Start(second, 1, nil)
	time.Sleep(30 * time.Millisecond)
	p.poll()
	if !p.loading {
		t.Fatalf("a decode ran while another one held the gate: two full decodes can be alive at once")
	}
	p.decoder.gate.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for p.loading && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		p.poll()
	}
	if p.loading || p.natural != image.Pt(20, 12) {
		t.Fatalf("the preview shows %v (loading=%v), want the second image 20x12", p.natural, p.loading)
	}
	time.Sleep(30 * time.Millisecond)
	if n := len(p.results); n != 0 {
		t.Errorf("%d results of superseded decodes are still queued (each holds a decoded image)", n)
	}

	p.Start(first, 1, nil)
	p.Close()
	time.Sleep(50 * time.Millisecond)
	p.poll()
	if p.Open || p.loading || p.natural != (image.Point{}) {
		t.Errorf("a closed preview kept state: open=%v loading=%v natural=%v", p.Open, p.loading, p.natural)
	}
}
