package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const (
	// The frames of SmartDoc 2015, challenge 1: one file of a gigabyte.
	smartDocFrames = "https://github.com/jchazalon/smartdoc15-ch1-dataset/releases/download/v2.0.0/frames.tar.gz"
	smartDocSum    = "3acb8be143fc86c507d90d298097cba762e91a3abf7e2d35ccd5303e13a79eae"
	// The pictures of DocCornerDataset that were checked by hand.
	docCornerRows = "https://datasets-server.huggingface.co/rows?dataset=mapo80%2FDocCornerDataset&config=default&split=test_reviewed"
)

// fetch gets the pictures of the lists that are not there yet.
func fetch(dir, only string) error {
	for _, name := range lists(dir, only) {
		all, err := read(dir, name, true)
		if err != nil {
			return err
		}
		missing := map[string]*picture{}
		for _, p := range all {
			if _, err := os.Stat(filepath.Join(dir, p.file)); err != nil {
				missing[filepath.ToSlash(strings.TrimPrefix(p.file, name+string(filepath.Separator)))] = p
			}
		}
		fmt.Printf("%s: %d of %d pictures to get\n", name, len(missing), len(all))
		if len(missing) == 0 {
			continue
		}
		switch name {
		case "smartdoc":
			err = fetchSmartDoc(dir, missing)
		case "doccorner":
			err = fetchDocCorner(dir, missing)
		default:
			err = fetchEach(dir, missing)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// get asks for a file, a few times when the server is busy.
func get(url string) (*http.Response, error) {
	var last error
	for _, wait := range []time.Duration{0, 10 * time.Second, 60 * time.Second} {
		time.Sleep(wait)
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "testset-fetch/1.0 (document photo test set)")
		resp, err := http.DefaultClient.Do(req)
		if err == nil && resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		if err == nil {
			resp.Body.Close()
			err = fmt.Errorf("%s: %s", url, resp.Status)
		}
		last = err
	}
	return nil, last
}

// save writes a picture to its place in the folder of the test set.
func save(dir string, p *picture, r io.Reader) error {
	file := filepath.Join(dir, p.file)
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.Create(file + ".part")
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, io.LimitReader(r, 64<<20)); err != nil {
		f.Close()
		os.Remove(file + ".part")
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(file+".part", file)
}

// fetchSmartDoc reads the file with all frames as it comes in, and keeps the
// frames that are in the list.
func fetchSmartDoc(dir string, missing map[string]*picture) error {
	resp, err := get(smartDocFrames)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sum := sha256.New()
	zip, err := gzip.NewReader(io.TeeReader(resp.Body, sum))
	if err != nil {
		return err
	}
	frames := tar.NewReader(zip)
	got := 0
	for {
		h, err := frames.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		p := missing[path.Clean(h.Name)]
		if p == nil || h.Typeflag != tar.TypeReg {
			continue
		}
		if err := save(dir, p, frames); err != nil {
			return err
		}
		if got++; got%100 == 0 {
			fmt.Printf("  %d\n", got)
		}
	}
	io.Copy(io.Discard, resp.Body)
	if hex.EncodeToString(sum.Sum(nil)) != smartDocSum {
		return fmt.Errorf("the file is not the one that is expected: %s", smartDocFrames)
	}
	fmt.Printf("  %d pictures\n", got)
	return nil
}

// fetchDocCorner asks for the rows of the data set, a hundred at a time, and
// gets the pictures that are in the list.
func fetchDocCorner(dir string, missing map[string]*picture) error {
	got := 0
	for offset := 0; ; {
		resp, err := get(fmt.Sprintf("%s&offset=%d&length=100", docCornerRows, offset))
		if err != nil {
			return err
		}
		var page struct {
			Rows []struct {
				Row struct {
					Filename string `json:"filename"`
					Image    struct {
						Src string `json:"src"`
					} `json:"image"`
				} `json:"row"`
			} `json:"rows"`
			Total int `json:"num_rows_total"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return err
		}
		for _, r := range page.Rows {
			p := missing[path.Base(r.Row.Filename)]
			if p == nil {
				continue
			}
			img, err := get(r.Row.Image.Src)
			if err != nil {
				return err
			}
			err = save(dir, p, img.Body)
			img.Body.Close()
			if err != nil {
				return err
			}
			got++
		}
		offset += len(page.Rows)
		if len(page.Rows) == 0 || offset >= page.Total {
			break
		}
	}
	fmt.Printf("  %d pictures\n", got)
	return nil
}

// fetchEach gets every picture from where its line says that it is, slowly:
// they come from sites that are not there for this.
func fetchEach(dir string, missing map[string]*picture) error {
	got := 0
	for _, p := range missing {
		if !strings.HasPrefix(p.from, "https://") {
			continue
		}
		resp, err := get(p.from)
		if err != nil {
			fmt.Fprintln(os.Stderr, " ", err)
			continue
		}
		err = save(dir, p, resp.Body)
		resp.Body.Close()
		if err != nil {
			return err
		}
		got++
		time.Sleep(2 * time.Second)
	}
	fmt.Printf("  %d pictures\n", got)
	return nil
}
