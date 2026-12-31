package live

import (
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/WisewareOrg/WiseBenchManager/backend/internal/mock"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/store"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/test"
	"github.com/WisewareOrg/WiseBenchManager/backend/internal/upstream"
)

func TestAStorageThatIsGoneFromTheStartOnlyDelaysTheRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := mock.Empty()
		m.Run("apple", "").End("SUCCESS")
		up := httptest.NewTestServer(t, m)
		database := test.Database(t)
		past, err := store.Open(t.Context(), database)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(past.Close)
		back := test.Gone(t, database)
		jenkins := upstream.Jenkins{URL: "http://example.com/jenkins", User: "reader", Password: "secret", Transport: up.Client().Transport}

		go NewIntake(jenkins, past, func() {}).Run(t.Context())
		time.Sleep(10 * time.Second)
		back()
		time.Sleep(10 * time.Second)
		synctest.Wait()

		if runs, err := past.Builds(t.Context(), "apple", "-", "0"); err != nil || len(runs.Rows) != 1 {
			t.Errorf("once the storage is back: %+v, %v", runs, err)
		}
	})
}
