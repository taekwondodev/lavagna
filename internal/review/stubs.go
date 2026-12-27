package review

import (
	"errors"
	"io"
)

func loadDocs(cwd, repoRoot string, targets []string, stdin io.Reader) ([]DocView, error) {
	return nil, errors.New("markdown spec view is implemented in slice 2")
}

func loadVisuals(cwd string, targets []string) ([]VisualItem, map[string]*FrameBundle, map[string]VisualAsset, error) {
	return nil, nil, nil, errors.New("visual canvas is implemented in slice 3")
}
