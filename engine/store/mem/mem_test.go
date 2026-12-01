package mem_test

import (
	"testing"

	"github.com/og-inframan/rak/engine/store"
	"github.com/og-inframan/rak/engine/store/mem"
	"github.com/og-inframan/rak/engine/store/storetest"
)

func TestStore(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.DB { return mem.New() })
}
