package jsruntime

import (
	"embed"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
)

// assets holds the JS runtime helpers shipped with the app. They are byte-for
// -byte copies of the Android client's files, so a source pack that imports
// them gets the same behaviour here.
//
// The copies live under assets/lib and assets/vendor. Keeping them in the
// repository (rather than fetching them) is what makes a build reproducible.
//
//go:embed assets
var assetsFS embed.FS

// assetRoot is the prefix every embedded helper path carries.
const assetRoot = "assets"

// assetPrefix is the specifier prefix a pack uses for the helpers, matching
// Android's RuntimeModule.QUICKJS.readAsset("js/lib/…") convention.
const assetPrefix = "assets://js/"

var (
	assetsOnce sync.Once
	assets     map[string]string
	assetsErr  error
)

// loadAssets reads every embedded helper into memory once. The files are small
// (about 640 KB total) and every bundle build needs several of them.
func loadAssets() (map[string]string, error) {
	assetsOnce.Do(func() {
		assets = make(map[string]string, 8)
		assetsErr = fs.WalkDir(assetsFS, assetRoot, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			data, err := assetsFS.ReadFile(name)
			if err != nil {
				return err
			}
			// assets/lib/net.js  ->  assets://js/lib/net.js
			relative := strings.TrimPrefix(name, assetRoot+"/")
			assets[assetPrefix+relative] = string(data)
			return nil
		})
	})
	return assets, assetsErr
}

// lookupAsset resolves an "assets://js/…" specifier.
func lookupAsset(specifier string) (string, bool) {
	set, err := loadAssets()
	if err != nil {
		return "", false
	}
	source, ok := set[specifier]
	return source, ok
}

// AssetName lists the embedded helpers, for diagnostics.
func AssetName() []string {
	set, err := loadAssets()
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	return names
}

// moduleSource returns the source of one embedded helper by its relative path.
func moduleSource(relative string) (string, error) {
	set, err := loadAssets()
	if err != nil {
		return "", err
	}
	if source, ok := set[assetPrefix+relative]; ok {
		return source, nil
	}
	if source, ok := set[assetPrefix+path.Clean(relative)]; ok {
		return source, nil
	}
	return "", fmt.Errorf("jsruntime: unknown helper %q", relative)
}
