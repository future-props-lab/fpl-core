package taskstore

import (
	"context"
	"fmt"
	"testing"
)

func TestApplicationHistoryFiltersBeforeLimitAndDoesNotMatchPrefixes(t *testing.T) {
	store, _ := testStore(t)
	ctx := context.Background()
	own := request("own")
	own.ApplicationID = "dsh-left"
	task, _, err := store.Admit(ctx, own, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 501; i++ {
		other := request(fmt.Sprint(i))
		other.ApplicationID = "dsh-left-extra"
		if _, _, err = store.Admit(ctx, other, nil); err != nil {
			t.Fatal(err)
		}
	}
	items, err := store.ApplicationTasks(ctx, "dsh-left")
	if err != nil || len(items) != 1 || items[0].ID != task.ID {
		t.Fatal("foreign history displaced or leaked into application history", len(items), err)
	}
}
