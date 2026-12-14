package magpie

import g "github.com/Wei-Shaw/sub2api/internal/privacy/magpie/internal/pii/guard"

type Span = g.Span
type Model = g.Model

func LoadGuard(dir string) (*Model, error) { return g.Load(dir) }
