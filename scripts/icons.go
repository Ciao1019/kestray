//go:build ignore

// Run "go generate ./..." after changing the Kestray artwork.
// MyGo builds AppIcon.icns from resources/icon.png at packaging time.
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		log.Fatal("unable to determine script path")
	}
	return filepath.Dir(filepath.Dir(file))
}

func main() {
	root := repoRoot()
	dir := filepath.Join(root, "design", "logo", "v2")
	assets := filepath.Join(root, "cmd", "kestray", "assets")

	bird, err := ui.DecodeBitmap(read(filepath.Join(dir, "kestray.png")))
	if err != nil {
		log.Fatal(err)
	}
	menu := ui.MustParseSVG(read(filepath.Join(dir, "kestray-template.svg")))
	if unsupported := menu.Unsupported(); len(unsupported) != 0 {
		log.Fatal(unsupported)
	}
	templatePNG := encode(menu.Image(36, 36, nil))
	avatarPNG := encode(render(bird, 64, 0))
	write(filepath.Join(dir, "kestray-template.png"), templatePNG)
	write(filepath.Join(dir, "kestray-64.png"), avatarPNG)
	write(filepath.Join(assets, "kestray-template.png"), templatePNG)
	write(filepath.Join(assets, "kestray-64.png"), avatarPNG)
	write(filepath.Join(root, "resources", "icon.png"), encode(render(bird, 1024, 824)))
	write(filepath.Join(dir, "kestray.ico"), windowsIcon(bird))
}

// The 824 px tile in a 1024 px canvas keeps the Dock's standard inset.
// At taskbar sizes use the whole canvas for the face and its two feathers.
func render(bird *ui.Bitmap, size, tile int) image.Image {
	return ui.Render(func() {
		root := ui.Current().Root()
		root.Style(s.Background(s.Transparent), s.Align(s.Center), s.Justify(s.Center))
		if tile == 0 {
			ui.Image(bird).Style(s.Width(float32(size)), s.Height(float32(size)))
			return
		}
		w := float32(tile)
		ui.Box().Style(s.Width(w), s.Height(w), s.Radius(w*27/116),
			s.Background(s.Hex("#FFF8ED")), s.Align(s.Center), s.Justify(s.Center),
			s.Shadow(s.BoxShadow{Y: w / 80, Blur: w / 32, Color: s.RGBA(14, 19, 28, .16)}),
		).Children(func() {
			side := w * 110 / 116
			// Offset the transparent margin above the swept feathers.
			ui.Image(bird).Style(s.Width(side), s.Height(side), s.Translate(-w/128, -w/40))
		})
	}, size, size, 1)
}

// ICO directory entries use 0 for 256 px. Each entry points at one PNG.
func windowsIcon(bird *ui.Bitmap) []byte {
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	le := binary.LittleEndian
	header := le.AppendUint16([]byte{0, 0, 1, 0}, uint16(len(sizes)))
	offset := 6 + 16*len(sizes)
	var images []byte
	for _, size := range sizes {
		tile := 0
		if size >= 48 {
			tile = size - 2*(size/16)
		}
		data := encode(render(bird, size, tile))
		header = append(header, byte(size), byte(size), 0, 0, 1, 0, 32, 0)
		header = le.AppendUint32(header, uint32(len(data)))
		header = le.AppendUint32(header, uint32(offset+len(images)))
		images = append(images, data...)
	}
	return append(header, images...)
}

func encode(img image.Image) []byte {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

func read(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	return data
}

func write(path string, data []byte) {
	if err := os.WriteFile(path, data, 0644); err != nil {
		log.Fatal(err)
	}
}
