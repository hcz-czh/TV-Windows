// Package jsruntime runs the JS source packs the Android client runs.
//
// A source pack is an ES module that imports its runtime helpers from a set of
// well-known specifiers ("catvod", "catvod:host", "assets://js/lib/net.js", …).
// Two things have to happen before it can run here:
//
//  1. bundle: esbuild turns the module graph, including the embedded helpers
//     and the vendor libraries (cheerio, crypto-js, gbk), into one IIFE;
//  2. host: a goja VM gets the bundle plus the host bridge the helpers call
//     into, and the spider's 14 methods are invoked through it.
//
// Java: quickjs/src/main/java/com/fongmi/quickjs/{crawler/Spider.java,method/Global.java}
package jsruntime
