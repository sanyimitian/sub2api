package service

import (
	"bytes"
	"container/list"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"os"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/sync/singleflight"
)

const drawingThumbnailBudget = 32 << 20

type drawingThumbnail struct {
	id   string
	data []byte
}
type drawingThumbnailCache struct {
	mu    sync.Mutex
	items map[string]*list.Element
	lru   list.List
	bytes int
	jobs  singleflight.Group
	init  sync.Once
	slots chan struct{}
}

func (c *drawingThumbnailCache) get(id string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.items[id]; e != nil {
		c.lru.MoveToFront(e)
		return e.Value.(drawingThumbnail).data
	}
	return nil
}
func (c *drawingThumbnailCache) put(id string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = make(map[string]*list.Element)
	}
	if c.items[id] != nil {
		return
	}
	c.items[id] = c.lru.PushFront(drawingThumbnail{id, data})
	c.bytes += len(data)
	for c.bytes > drawingThumbnailBudget || c.lru.Len() > 256 {
		e := c.lru.Back()
		item := e.Value.(drawingThumbnail)
		delete(c.items, item.id)
		c.bytes -= len(item.data)
		c.lru.Remove(e)
	}
}

// Ownership is checked on every request, including cache hits. Derivatives stay
// in bounded RAM so they consume neither user quota nor additional disk space.
func (s *DrawingService) Thumbnail(ctx context.Context, user int64, id string) ([]byte, error) {
	path, _, err := s.Asset(ctx, user, id)
	if err != nil {
		return nil, err
	}
	if data := s.thumbnails.get(id); data != nil {
		return data, nil
	}
	c := &s.thumbnails
	c.init.Do(func() { c.slots = make(chan struct{}, 2) })
	result := c.jobs.DoChan(id, func() (any, error) {
		if data := c.get(id); data != nil {
			return data, nil
		}
		select {
		case c.slots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		defer func() { <-c.slots }()
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, DrawingMaxImageBytes+1))
		if err != nil {
			return nil, err
		}
		data, err := makeDrawingThumbnail(raw)
		if err == nil {
			c.put(id, data)
		}
		return data, err
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.([]byte), nil
	}
}

func makeDrawingThumbnail(raw []byte) ([]byte, error) {
	if _, err := ParseDrawingImage(raw, DrawingMaxImageBytes); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, fmt.Errorf("invalid image dimensions")
	}
	if w > 512 || h > 512 {
		if w >= h {
			h = max(1, h*512/w)
			w = 512
		} else {
			w = max(1, w*512/h)
			h = 512
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: 80}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
