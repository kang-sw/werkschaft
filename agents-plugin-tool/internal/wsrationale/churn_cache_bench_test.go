package wsrationale

// churnBenchWithCorpusCache returns opts with a fresh, empty corpus cache
// attached. It is the ONLY helper in the churn benchmarks that names a
// post-change symbol (Options.CorpusCache): on the pre-change tree this
// file is overlaid with a no-op of the identical signature,
//
//	func churnBenchWithCorpusCache(opts Options) Options { return opts }
//
// so the warm-cache benchmark degrades to the uncached one there while
// every other churn benchmark file compiles unchanged on both trees.
func churnBenchWithCorpusCache(opts Options) Options {
	opts.CorpusCache = NewCorpusCache(CorpusCacheLimits{})
	return opts
}
