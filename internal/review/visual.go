package review

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	MaxVisualBytes     = 16 << 20
	MaxBundleBytes     = 16 << 20
	MaxBundleFileCount = 64
)

var allowedBundleTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".htm":   "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".mjs":   "text/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".svg":   "image/svg+xml",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".jpeg":  "image/jpeg",
	".webp":  "image/webp",
	".gif":   "image/gif",
	".woff":  "font/woff",
	".woff2": "font/woff2",
	".ttf":   "font/ttf",
}

var imageMIMEByExt = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".webp": "image/webp",
	".gif":  "image/gif",
}

func loadVisuals(cwd string, targets []string) ([]VisualItem, map[string]*FrameBundle, map[string]VisualAsset, error) {
	var (
		items  []VisualItem
		frames = map[string]*FrameBundle{}
		assets = map[string]VisualAsset{}
		nextID = 1
	)

	addImageOrSVG := func(absPath, displayName, group string) error {
		info, err := os.Lstat(absPath)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("visual %q must be a regular file", displayName)
		}
		if info.Size() > MaxVisualBytes {
			return fmt.Errorf("visual %q exceeds %d bytes", displayName, MaxVisualBytes)
		}
		b, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		ext := strings.ToLower(filepath.Ext(absPath))
		kind := "image"
		ct := ""
		if ext == ".svg" {
			kind = "svg"
			ct = "image/svg+xml"
		} else {
			detected := http.DetectContentType(b)
			want, ok := imageMIMEByExt[ext]
			if !ok || (detected != want && !(ext == ".jpg" && detected == "image/jpeg")) {
				return fmt.Errorf("visual %q is not a valid PNG, JPEG, WebP, GIF, or SVG", displayName)
			}
			ct = detected
		}

		id := fmt.Sprintf("v-%d", nextID)
		nextID++
		assets[id] = VisualAsset{Path: absPath, ContentType: ct, Data: b}
		items = append(items, VisualItem{
			ID:    id,
			Name:  filepath.Base(displayName),
			Path:  displayName,
			Kind:  kind,
			URL:   "visual/" + id,
			Group: group,
		})
		return nil
	}

	addSingleHTML := func(absPath, displayName, group string) error {
		info, err := os.Lstat(absPath)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("visual %q must be a regular file", displayName)
		}
		if info.Size() > MaxVisualBytes {
			return fmt.Errorf("visual %q exceeds %d bytes", displayName, MaxVisualBytes)
		}
		b, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		entry := filepath.Base(absPath)
		id := fmt.Sprintf("v-%d", nextID)
		nextID++
		key := randomHex(16)
		frames[id] = &FrameBundle{
			Key:   key,
			Entry: entry,
			Files: map[string]VisualAsset{
				entry: {Path: absPath, ContentType: "text/html; charset=utf-8", Data: b},
			},
		}
		items = append(items, VisualItem{
			ID:       id,
			Name:     entry,
			Path:     displayName,
			Kind:     "html",
			FrameURL: "/f/" + key + "/" + (&url.URL{Path: entry}).EscapedPath(),
			Group:    group,
		})
		return nil
	}

	addHTMLBundle := func(dir, entryRel, displayName, group string) error {
		files := map[string]VisualAsset{}
		totalBytes := 0
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("symlinks are not allowed in visual bundle %q", displayName)
			}
			if d.IsDir() {
				if (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") && p != dir {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			ct, ok := allowedBundleTypes[ext]
			if !ok {
				return nil
			}
			if len(files) >= MaxBundleFileCount {
				return fmt.Errorf("visual bundle %q exceeds %d files", displayName, MaxBundleFileCount)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			totalBytes += int(info.Size())
			if totalBytes > MaxBundleBytes {
				return fmt.Errorf("visual bundle %q exceeds %d bytes", displayName, MaxBundleBytes)
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			rel = path.Clean(filepath.ToSlash(rel))
			files[rel] = VisualAsset{Path: p, ContentType: ct, Data: b}
			return nil
		})
		if err != nil {
			return err
		}
		if _, ok := files[entryRel]; !ok {
			return fmt.Errorf("entry file %q not found in %q", entryRel, displayName)
		}
		id := fmt.Sprintf("v-%d", nextID)
		nextID++
		key := randomHex(16)
		frames[id] = &FrameBundle{Key: key, Entry: entryRel, Files: files}
		items = append(items, VisualItem{
			ID:       id,
			Name:     filepath.Base(displayName),
			Path:     displayName,
			Kind:     "html",
			FrameURL: "/f/" + key + "/" + (&url.URL{Path: entryRel}).EscapedPath(),
			Group:    group,
		})
		return nil
	}

	type targetSpec struct {
		abs          string
		disp         string
		info         os.FileInfo
		isVariantDir bool
		group        string
	}
	specs := make([]targetSpec, 0, len(targets))
	variantDirCount := 0
	baseCounts := map[string]int{}

	for _, abs := range targets {
		info, err := os.Lstat(abs)
		if err != nil {
			return nil, nil, nil, err
		}
		disp := displayPath(cwd, "", abs)
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, nil, nil, fmt.Errorf("symlinks are not allowed as visual targets: %q", disp)
		}
		isVariantDir := false
		if info.IsDir() {
			idx, err := os.Lstat(filepath.Join(abs, "index.html"))
			if err != nil || !idx.Mode().IsRegular() {
				isVariantDir = true
				variantDirCount++
				baseCounts[filepath.Base(abs)]++
			}
		}
		specs = append(specs, targetSpec{abs: abs, disp: disp, info: info, isVariantDir: isVariantDir})
	}

	grouped := variantDirCount >= 2
	if grouped {
		usedGroups := map[string]bool{}
		for i := range specs {
			if !specs[i].isVariantDir {
				continue
			}
			name := filepath.Base(specs[i].abs)
			if name == "." || name == string(filepath.Separator) || baseCounts[name] > 1 {
				name = filepath.ToSlash(specs[i].disp)
			}
			if usedGroups[name] {
				base := name
				for n := 2; usedGroups[name]; n++ {
					name = fmt.Sprintf("%s#%d", base, n)
				}
			}
			specs[i].group = name
			usedGroups[name] = true
		}
		looseGroup := "Other"
		for usedGroups[looseGroup] {
			looseGroup += "+"
		}
		for i := range specs {
			if !specs[i].isVariantDir {
				specs[i].group = looseGroup
			}
		}
	}

	for _, sp := range specs {
		abs, disp, info, group := sp.abs, sp.disp, sp.info, sp.group
		if info.IsDir() {
			if !sp.isVariantDir {
				// Directory has index.html: treat as one interactive HTML bundle.
				if err := addHTMLBundle(abs, "index.html", disp, group); err != nil {
					return nil, nil, nil, err
				}
				continue
			}
			// Otherwise load visual options inside the directory in deterministic order:
			// HTML files, images/SVGs, and child bundle directories containing index.html.
			entries, err := os.ReadDir(abs)
			if err != nil {
				return nil, nil, nil, err
			}
			type dirOption struct {
				name     string
				fullPath string
				kind     string // "html", "image", "bundle"
			}
			var found []dirOption
			for _, e := range entries {
				name := e.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" {
					continue
				}
				full := filepath.Join(abs, name)
				if e.Type()&os.ModeSymlink != 0 {
					return nil, nil, nil, fmt.Errorf("symlinks are not allowed in visual directory %q", disp)
				}
				if e.IsDir() {
					idx, err := os.Lstat(filepath.Join(full, "index.html"))
					if err == nil && idx.Mode()&os.ModeSymlink != 0 {
						return nil, nil, nil, fmt.Errorf("symlinks are not allowed in visual directory %q", disp)
					}
					if err == nil && idx.Mode().IsRegular() {
						found = append(found, dirOption{name: name, fullPath: full, kind: "bundle"})
					}
					continue
				}
				ext := strings.ToLower(filepath.Ext(name))
				switch {
				case ext == ".html" || ext == ".htm":
					found = append(found, dirOption{name: name, fullPath: full, kind: "html"})
				case ext == ".svg" || imageMIMEByExt[ext] != "":
					found = append(found, dirOption{name: name, fullPath: full, kind: "image"})
				}
			}
			slices.SortFunc(found, func(a, b dirOption) int { return strings.Compare(a.name, b.name) })
			if len(found) == 0 {
				return nil, nil, nil, fmt.Errorf("directory %q contains no index.html, HTML files, images, or SVGs", disp)
			}
			for _, opt := range found {
				optDisp := displayPath(cwd, "", opt.fullPath)
				var err error
				switch opt.kind {
				case "bundle":
					err = addHTMLBundle(opt.fullPath, "index.html", optDisp, group)
				case "html":
					err = addSingleHTML(opt.fullPath, optDisp, group)
				default:
					err = addImageOrSVG(opt.fullPath, optDisp, group)
				}
				if err != nil {
					return nil, nil, nil, err
				}
			}
			continue
		}

		ext := strings.ToLower(filepath.Ext(abs))
		if ext == ".html" || ext == ".htm" {
			if err := addSingleHTML(abs, disp, group); err != nil {
				return nil, nil, nil, err
			}
			continue
		}
		if err := addImageOrSVG(abs, disp, group); err != nil {
			return nil, nil, nil, err
		}
	}

	if len(items) == 0 {
		return nil, nil, nil, errors.New("no visual artifacts loaded")
	}
	return items, frames, assets, nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
