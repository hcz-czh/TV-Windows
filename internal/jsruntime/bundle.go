package jsruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// bundleVersion invalidates every cached bundle when the wrapper or the
// embedded helpers change meaning. Bump it whenever the packaging contract
// changes, not on every commit.
const bundleVersion = "2"

// packSpecifier is the virtual name the source pack is served under. Using a
// name rather than a path keeps the wrapper identical for local and remote
// packs.
const packSpecifier = "tv:pack"

// wrapperSource plays the role of the Android client's js/lib/spider.js: it
// validates the pack's default export, wraps the spider's methods so every
// answer comes back as JSON text, and hands the result to the host bridge.
// __SPECIFIER__ is replaced with the pack's specifier for error messages.
//
// Keeping this a copy of the upstream wrapper is deliberate: sources in the
// wild depend on its exact error messages.
const wrapperSource = `
import * as entry from 'tv:pack';
import host from 'catvod:host';
import {Spider} from 'catvod';
import {stringify} from 'assets://js/lib/net.js';
import {dialogActions} from 'assets://js/lib/dialog.js';

if (typeof entry.default !== 'function' || !(entry.default.prototype instanceof Spider)) throw new TypeError('Spider requires a default class extending Spider');
host.attach(createSpider(new entry.default()), dialogActions);

function createSpider(api) {
    const wrapped = Object.create(api);
    for (const name of ['homeContent', 'homeVideoContent', 'categoryContent', 'detailContent', 'searchContent', 'playerContent', 'liveContent', 'action']) bindSpiderMethod(wrapped, api, name, true);
    for (const name of ['init', 'proxy', 'manualVideoCheck', 'isVideoFormat']) bindSpiderMethod(wrapped, api, name, false);
    bindDanmaku(wrapped, api);
    return wrapped;
}

function output(value, method) {
    if (method === 'liveContent' && typeof value === 'string') return value;
    if (!value || typeof value !== 'object') throw new TypeError('Spider data must be an object or array');
    const json = stringify(value);
    if (json[0] !== '{' && json[0] !== '[') throw new TypeError('Spider data must be an object or array');
    return json;
}

function bindSpiderMethod(wrapped, api, name, serialize) {
    Object.defineProperty(wrapped, name, {
        value: async function(...args) {
            const value = await api[name](...args);
            return serialize ? output(value, name) : value;
        },
        writable: true, configurable: true, enumerable: true
    });
}

function bindDanmaku(wrapped, api) {
    const danmakus = new Map();
    wrapped.startDanmaku = async function(id, token) {
        const stop = await api.danmaku(id, item => {
            if (!item || typeof item !== 'object' || Array.isArray(item)) throw new TypeError('Danmaku must be an object');
            host.emitDanmaku(token, item);
        });
        if (typeof stop !== 'function') throw new TypeError('danmaku must return a stop function');
        danmakus.set(token, stop);
    };
    wrapped.stopDanmaku = async function(token) {
        const stop = danmakus.get(token);
        danmakus.delete(token);
        if (stop) await stop();
    };
}
`

// Bundle is a source pack turned into something goja can run.
type Bundle struct {
	// JS is the IIFE that defines globalThis.__tv.
	JS string
	// Key is the cache key the bundle was stored under.
	Key string
	// Name is the source pack's specifier, kept for error messages.
	Name string
}

// Bundler turns source packs into IIFEs.
//
// esbuild is used as a library, so no Node installation is needed. The virtual
// modules shadow anything a pack might import from the network: a pack must
// never fetch its own runtime helpers, because a fetched copy would not match
// the host bridge this build provides.
type Bundler struct {
	// CacheDir stores built bundles. Empty disables the cache.
	CacheDir string
	// WorkDir is where a remote pack is written before bundling, so relative
	// imports inside it resolve the way they do on Android. Empty uses the
	// system temporary directory.
	WorkDir string
	// Fetch loads a remote source pack (the specifier is an http(s) url).
	Fetch func(specifier string) (string, error)
	// Minify shrinks the bundles at the cost of slower builds.
	Minify bool
}

// helperSpecifiers maps the specifiers a pack may import to embedded helpers.
var helperSpecifiers = map[string]string{
	"catvod:host": "lib/host.js",
	"catvod":      "lib/catvod.js",
	"cheerio":     "vendor/cheerio.min.js",
	"crypto-js":   "vendor/crypto-js.js",
	"gbk.js":      "vendor/gbk.js",
	"iconv-lite":  "vendor/gbk.js",
}

// Build packages one source pack.
//
// specifier is what the subscription's site.api holds: a remote .js URL or a
// local file path. The returned bundle defines `var __tv = (() => …)()` and
// exposes `__tv.default` as the spider's factory function.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/crawler/Spider.java#createObj
// evaluates the pack and then the wrapper in js/lib/spider.js.
func (b *Bundler) Build(specifier string) (*Bundle, error) {
	source, err := b.read(specifier)
	if err != nil {
		return nil, err
	}
	key := bundleKey(specifier, source)
	if cached, ok := b.readCache(key); ok {
		return &Bundle{JS: cached, Key: key, Name: specifier}, nil
	}
	js, err := b.bundle(specifier, source)
	if err != nil {
		return nil, err
	}
	b.writeCache(key, js)
	return &Bundle{JS: js, Key: key, Name: specifier}, nil
}

// read loads a pack from a local path or a remote url.
func (b *Bundler) read(specifier string) (string, error) {
	if strings.HasPrefix(specifier, "http://") || strings.HasPrefix(specifier, "https://") {
		if b.Fetch == nil {
			return "", fmt.Errorf("jsruntime: cannot fetch %s: no fetcher configured", specifier)
		}
		return b.Fetch(specifier)
	}
	if strings.HasPrefix(specifier, "assets://js/") {
		if source, ok := lookupAsset(specifier); ok {
			return source, nil
		}
	}
	data, err := os.ReadFile(specifier)
	if err != nil {
		return "", fmt.Errorf("jsruntime: read %s: %w", specifier, err)
	}
	return string(data), nil
}

// bundle runs esbuild over the pack and the wrapper.
func (b *Bundler) bundle(specifier, source string) (string, error) {
	build := api.BuildOptions{
		Stdin: &api.StdinOptions{
			Contents:   wrapperSource,
			ResolveDir: b.resolveDir(),
			Sourcefile: "entry.js",
			Loader:     api.LoaderJS,
		},
		Bundle:            true,
		Format:            api.FormatIIFE,
		Platform:          api.PlatformBrowser,
		Target:            api.ES2020,
		GlobalName:        "__tv",
		Write:             false,
		Sourcemap:         api.SourceMapNone,
		LegalComments:     api.LegalCommentsNone,
		TreeShaking:       api.TreeShakingFalse,
		Plugins:           []api.Plugin{b.plugin(specifier, source)},
		MinifyWhitespace:  b.Minify,
		MinifyIdentifiers: b.Minify,
		MinifySyntax:      b.Minify,
		LogLevel:          api.LogLevelSilent,
	}
	result := api.Build(build)
	if len(result.Errors) > 0 {
		return "", fmt.Errorf("jsruntime: bundle %s: %s", specifier, formatMessages(result.Errors))
	}
	if len(result.OutputFiles) != 1 {
		return "", fmt.Errorf("jsruntime: bundle %s: %d output files", specifier, len(result.OutputFiles))
	}
	return string(result.OutputFiles[0].Contents), nil
}

// plugin resolves the runtime helpers from memory and everything else from the
// filesystem, so relative imports inside a pack behave normally.
func (b *Bundler) plugin(specifier, packSource string) api.Plugin {
	return api.Plugin{
		Name: "tv",
		Setup: func(build api.PluginBuild) {
			build.OnResolve(api.OnResolveOptions{Filter: `^tv:pack$`}, func(api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: packSpecifier, Namespace: "tv-pack"}, nil
			})
			build.OnResolve(api.OnResolveOptions{Filter: `.*`}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if relative, ok := helperSpecifiers[args.Path]; ok {
					return api.OnResolveResult{Path: relative, Namespace: "tv-helper"}, nil
				}
				if strings.HasPrefix(args.Path, assetPrefix) {
					if _, ok := lookupAsset(args.Path); ok {
						return api.OnResolveResult{Path: args.Path, Namespace: "tv-helper"}, nil
					}
				}
				// A pack served from a URL may import its siblings by
				// relative path: drpy2.min.js pulls in
				// ./drpy-core-lite.min.js. There is no file on disk to
				// resolve against, so the URL is resolved and fetched, which
				// is what Module.normalize does on Android.
				if target, ok := b.remoteSibling(specifier, args.Importer, args.Path); ok {
					return api.OnResolveResult{Path: target, Namespace: "tv-remote"}, nil
				}
				// Everything else is a real path relative to the importer;
				// returning an empty result lets esbuild do its normal
				// resolution.
				return api.OnResolveResult{}, nil
			})
			build.OnResolve(api.OnResolveOptions{Filter: `.*`, Namespace: "tv-remote"}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				// Remote modules import each other the same way.
				if target, ok := b.remoteSibling(specifier, args.Importer, args.Path); ok {
					return api.OnResolveResult{Path: target, Namespace: "tv-remote"}, nil
				}
				return api.OnResolveResult{}, fmt.Errorf("jsruntime: cannot resolve %q from %s", args.Path, args.Importer)
			})
			build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "tv-remote"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				source, err := b.read(args.Path)
				if err != nil {
					return api.OnLoadResult{}, err
				}
				return loadResult(source, api.LoaderJS)
			})
			build.OnResolve(api.OnResolveOptions{Filter: `.*`, Namespace: "tv-helper"}, func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				// A helper may import its siblings: assets://js/lib/catvod.js
				// pulls in ./net.js, exactly like Module.normalize does on
				// Android by resolving against the importer.
				resolved, ok := resolveHelperPath(args.Importer, args.Path)
				if !ok {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: resolved, Namespace: "tv-helper"}, nil
			})
			build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "tv-pack"}, func(api.OnLoadArgs) (api.OnLoadResult, error) {
				return loadResult(packSource, api.LoaderJS)
			})
			build.OnLoad(api.OnLoadOptions{Filter: `.*`, Namespace: "tv-helper"}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				var source string
				if strings.HasPrefix(args.Path, assetPrefix) {
					embedded, ok := lookupAsset(args.Path)
					if !ok {
						return api.OnLoadResult{}, fmt.Errorf("jsruntime: unknown helper %q", args.Path)
					}
					source = embedded
				} else {
					embedded, err := moduleSource(args.Path)
					if err != nil {
						return api.OnLoadResult{}, err
					}
					source = embedded
				}
				loader := api.LoaderJS
				if strings.HasSuffix(args.Path, ".json") {
					loader = api.LoaderJSON
				}
				return loadResult(source, loader)
			})
		},
	}
}

func loadResult(source string, loader api.Loader) (api.OnLoadResult, error) {
	return api.OnLoadResult{Contents: &source, Loader: loader}, nil
}

// resolveHelperPath resolves a relative import made by an embedded helper.
// Importer holds the helper's path inside the asset tree, so ./net.js from
// lib/catvod.js becomes lib/net.js; absolute asset urls pass through.
func resolveHelperPath(importer, path string) (string, bool) {
	if strings.HasPrefix(path, assetPrefix) {
		if _, ok := lookupAsset(path); ok {
			return path, true
		}
		return "", false
	}
	if !strings.HasPrefix(path, "./") && !strings.HasPrefix(path, "../") {
		return "", false
	}
	base := importer
	if strings.HasPrefix(base, assetPrefix) {
		base = base[len(assetPrefix):]
	}
	joined := pathpkg.Join(pathpkg.Dir(base), path)
	if trimmed := strings.TrimPrefix(joined, "./"); trimmed != joined {
		joined = trimmed
	}
	if _, ok := lookupAsset(assetPrefix + joined); !ok {
		return "", false
	}
	return joined, true
}

// remoteSibling resolves a relative import made by a pack served from a URL.
//
// importer is the module the import appeared in: the pack's own URL for the
// first level, or the URL of the module being loaded deeper in. A bare
// specifier is not relative and is left to the other resolvers.
func (b *Bundler) remoteSibling(specifier, importer, name string) (string, bool) {
	// An embedded helper imports its siblings too ("lib/catvod.js" pulls in
	// ./net.js), and those must come from the asset tree, not the network:
	// a fetched copy would not match the host bridge this build provides.
	// This resolver runs before the helper one, so the case is excluded
	// here rather than left to ordering.
	if _, ok := lookupAsset(assetPrefix + strings.TrimPrefix(importer, assetPrefix)); ok {
		return "", false
	}
	base := importer
	if !isRemoteURL(base) {
		if !isRemoteURL(specifier) {
			return "", false
		}
		base = specifier
	}
	if !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
		return "", false
	}
	resolved, ok := resolveURL(base, name)
	if !ok {
		return "", false
	}
	return resolved, true
}

// isRemoteURL reports whether spec is an http(s) URL.
func isRemoteURL(spec string) bool {
	return strings.HasPrefix(spec, "http://") || strings.HasPrefix(spec, "https://")
}

// resolveURL joins a relative reference onto base.
//
// A plain path join would be wrong here: proxy URLs such as
// https://gh-proxy.org/https://host/x.js carry a second scheme inside their
// path, and folding the "//" would turn it into "https:/host".
func resolveURL(base, ref string) (string, bool) {
	parsed, err := url.Parse(base)
	if err != nil || parsed.Host == "" {
		return "", false
	}
	rel, err := url.Parse(ref)
	if err != nil {
		return "", false
	}
	return parsed.ResolveReference(rel).String(), true
}

// resolveDir is the directory esbuild resolves relative imports from. The
// wrapper only imports virtual modules, so the working directory is fine; the
// pack's own relative imports resolve against its own path.
func (b *Bundler) resolveDir() string {
	if b.WorkDir != "" {
		if absolute, err := filepath.Abs(b.WorkDir); err == nil {
			return absolute
		}
		return b.WorkDir
	}
	if dir, err := os.Getwd(); err == nil {
		return dir
	}
	return "."
}

// formatMessages renders esbuild's diagnostics the way a JS source author can
// act on them.
func formatMessages(messages []api.Message) string {
	parts := make([]string, 0, len(messages))
	for _, message := range messages {
		if location := message.Location; location != nil {
			parts = append(parts, fmt.Sprintf("%s:%d:%d: %s", location.File, location.Line, location.Column, message.Text))
			continue
		}
		parts = append(parts, message.Text)
	}
	return strings.Join(parts, "; ")
}

// bundleKey identifies a bundle by its inputs, so an edited pack or a new
// helper set rebuilds while an unchanged one is served from disk.
func bundleKey(specifier, source string) string {
	sum := sha256.New()
	fmt.Fprintf(sum, "v%s\n%s\n%s\ncheerio:%d\ncryptojs:%d\ngbk:%d\n",
		bundleVersion, specifier, source,
		len(mustAsset("vendor/cheerio.min.js")),
		len(mustAsset("vendor/crypto-js.js")),
		len(mustAsset("vendor/gbk.js")),
	)
	return hex.EncodeToString(sum.Sum(nil))[:32]
}

func (b *Bundler) cachePath(key string) string {
	if b.CacheDir == "" {
		return ""
	}
	return filepath.Join(b.CacheDir, key+".js")
}

func (b *Bundler) readCache(key string) (string, bool) {
	name := b.cachePath(key)
	if name == "" {
		return "", false
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", false
	}
	return string(data), true
}

func (b *Bundler) writeCache(key, js string) {
	name := b.cachePath(key)
	if name == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return
	}
	// A half-written bundle would fail to parse, so it lands under a
	// temporary name first.
	tmp := name + ".tmp"
	if err := os.WriteFile(tmp, []byte(js), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, name)
}

func mustAsset(relative string) string {
	source, err := moduleSource(relative)
	if err != nil {
		panic(err)
	}
	return source
}
