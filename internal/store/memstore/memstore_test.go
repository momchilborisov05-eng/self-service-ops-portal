package memstore_test

import (
	"testing"
	"time"

	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/requests"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/memstore"
	"github.com/momchilborisov05-eng/self-service-ops-portal/internal/store/storetest"
)

func TestMemstore(t *testing.T) {
	storetest.Run(t, func(t *testing.T, now func() time.Time) requests.Store {
		return memstore.New(now)
	})
}
