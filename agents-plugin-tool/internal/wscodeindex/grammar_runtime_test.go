package wscodeindex

import (
	"context"

	"github.com/odvcencio/gotreesitter"
)

// language is the test shorthand for lease that drops the handout lease at
// once. A remembered SQL language stays loadable through its LRU entry's own
// lease; tests that exercise SQL residency windows call lease directly.
func (l *grammarLoader) language(ctx context.Context, opts Options, name string) (*gotreesitter.Language, string, error) {
	lang, release, status, err := l.lease(ctx, opts, name)
	release()
	return lang, status, err
}
