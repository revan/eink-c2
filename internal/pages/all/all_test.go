package all_test

import (
	"testing"

	"github.com/revan/eink-c2/internal/config"
	"github.com/revan/eink-c2/internal/pages"
	"github.com/revan/eink-c2/internal/pages/all"
)

// The example config must stay valid as pages and config change.
func TestExampleConfig(t *testing.T) {
	cfg, err := config.Load("../../../eink-c2.example.hujson", all.Registry(), pages.Env{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Devices) != 2 {
		t.Errorf("%d devices", len(cfg.Devices))
	}
}
