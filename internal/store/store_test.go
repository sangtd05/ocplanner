package store

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStoreReopenExistingSchema(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("re%d", time.Now().UnixNano())
	c := Collection{User: user, Kind: KindCalendar, ID: "default", Name: "Reopen", Description: "", Color: "", Components: "VEVENT,VTODO"}
	if err := store.CreateCollection(ctx, c); err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	cfg := testDBConfig(t)
	again, err := Open(ctx, cfg)
	if err != nil {
		t.Fatalf("second Open on existing schema: %v", err)
	}
	defer again.Close()
	if got, err := again.GetCollection(ctx, user, KindCalendar, "default"); err != nil || got.Name != "Reopen" {
		t.Fatalf("collection after reopen = %+v err=%v", got, err)
	}
}

func TestStoreRoundTripData(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("rt%d", time.Now().UnixNano())
	c := Collection{
		User: user, Kind: KindCalendar, ID: "c1",
		Name: "Lịch làm việc", Description: "Mô tả có tiếng Việt", Color: "#aabbcc", Components: "VEVENT,VTODO",
	}
	if err := store.CreateCollection(ctx, c); err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if err := store.CreateCollection(ctx, c); err != ErrExists {
		t.Fatalf("duplicate CreateCollection err = %v, want ErrExists", err)
	}
	got, err := store.GetCollection(ctx, user, KindCalendar, "c1")
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if got.Name != c.Name || got.Description != c.Description || got.Color != c.Color || got.Components != c.Components || got.Ctag != 1 {
		t.Fatalf("collection round trip mismatch: %+v", got)
	}

	blob := bytes.Repeat([]byte("ăâêôơưđ Vietnamese payload \x00\xff"), 4096)
	mod := time.Date(2026, 12, 28, 10, 11, 12, 123456000, time.UTC)
	if err := store.PutObject(ctx, user, KindCalendar, "c1", "big.ics", "uid-big", strings.Repeat("a", 64), mod, blob); err != nil {
		t.Fatalf("PutObject: %v", err)
	}
	obj, err := store.GetObject(ctx, user, KindCalendar, "c1", "big.ics")
	if err != nil {
		t.Fatalf("GetObject: %v", err)
	}
	if !bytes.Equal(obj.Data, blob) {
		t.Fatalf("blob round trip mismatch: got %d bytes, want %d", len(obj.Data), len(blob))
	}
	if obj.Size != int64(len(blob)) {
		t.Fatalf("size = %d, want %d", obj.Size, len(blob))
	}
	if !obj.ModTime.Equal(mod) {
		t.Fatalf("mod_time = %s, want %s", obj.ModTime, mod)
	}
	if obj.Seq != 2 {
		t.Fatalf("seq = %d, want 2", obj.Seq)
	}

	list, err := store.ListCollections(ctx, user, KindCalendar)
	if err != nil || len(list) != 1 || list[0].ID != "c1" {
		t.Fatalf("ListCollections = %+v err=%v", list, err)
	}
	objs, err := store.ListObjects(ctx, user, KindCalendar, "c1")
	if err != nil || len(objs) != 1 || objs[0].Resource != "big.ics" {
		t.Fatalf("ListObjects = %+v err=%v", objs, err)
	}

	if conflict, err := store.UIDConflict(ctx, user, KindCalendar, "c1", "uid-big", "other.ics"); err != nil || !conflict {
		t.Fatalf("UIDConflict = %v err=%v", conflict, err)
	}
	if conflict, err := store.UIDConflict(ctx, user, KindCalendar, "c1", "uid-big", "big.ics"); err != nil || conflict {
		t.Fatalf("UIDConflict self = %v err=%v", conflict, err)
	}

	if err := store.UpdateCollection(ctx, Collection{User: user, Kind: KindCalendar, ID: "c1", Name: "Đổi tên"}); err != nil {
		t.Fatalf("UpdateCollection: %v", err)
	}
	got, _ = store.GetCollection(ctx, user, KindCalendar, "c1")
	if got.Ctag != 3 || got.Name != "Đổi tên" {
		t.Fatalf("after update ctag=%d name=%q", got.Ctag, got.Name)
	}
}

func TestStoreTombstoneAndDeadPropsUpsert(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("td%d", time.Now().UnixNano())
	if err := store.CreateCollection(ctx, Collection{User: user, Kind: KindCalendar, ID: "c1", Components: "VEVENT"}); err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	put := func() {
		t.Helper()
		if err := store.PutObject(ctx, user, KindCalendar, "c1", "e.ics", "u1", "etag", time.Now().UTC(), []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")); err != nil {
			t.Fatalf("PutObject: %v", err)
		}
	}
	put()
	if err := store.DeleteObject(ctx, user, KindCalendar, "c1", "e.ics"); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if err := store.DeleteObject(ctx, user, KindCalendar, "c1", "e.ics"); err != ErrNotFound {
		t.Fatalf("second delete err = %v, want ErrNotFound", err)
	}
	puts, err := store.ListObjectsSince(ctx, user, KindCalendar, "c1", 0)
	if err != nil || len(puts) != 0 {
		t.Fatalf("ListObjectsSince after delete = %+v err=%v", puts, err)
	}
	tombs, err := store.ListTombstonesSince(ctx, user, KindCalendar, "c1", 0)
	if err != nil || len(tombs) != 1 || tombs[0] != "e.ics" {
		t.Fatalf("tombstones = %+v err=%v", tombs, err)
	}
	put()
	if tombs, err := store.ListTombstonesSince(ctx, user, KindCalendar, "c1", 0); err != nil || len(tombs) != 0 {
		t.Fatalf("tombstones after re-put = %+v err=%v", tombs, err)
	}
	if err := store.DeleteObject(ctx, user, KindCalendar, "c1", "e.ics"); err != nil {
		t.Fatalf("delete after re-put: %v", err)
	}
	if tombstones, err := store.ListTombstonesSince(ctx, user, KindCalendar, "c1", 0); err != nil || len(tombstones) != 1 {
		t.Fatalf("tombstone upsert after re-put = %+v err=%v", tombstones, err)
	}
	objs, err := store.ListObjectsSince(ctx, user, KindCalendar, "c1", 0)
	if err != nil || len(objs) != 0 {
		t.Fatalf("object still listed after delete = %+v err=%v", objs, err)
	}

	path := "/caldav/" + user + "/"
	sets := []DeadProp{{Space: "urn:x-planner", Local: "settings", Raw: `{"a":1}`}}
	if err := store.SetDeadProps(ctx, user, path, sets, nil); err != nil {
		t.Fatalf("SetDeadProps: %v", err)
	}
	sets[0].Raw = `{"a":2,"b":"tiếng Việt"}`
	if err := store.SetDeadProps(ctx, user, path, sets, nil); err != nil {
		t.Fatalf("SetDeadProps overwrite: %v", err)
	}
	props, err := store.GetDeadProps(ctx, user, path)
	if err != nil || len(props) != 1 || props[0].Raw != sets[0].Raw {
		t.Fatalf("dead props = %+v err=%v", props, err)
	}
	if err := store.SetDeadProps(ctx, user, path, nil, []DeadPropKey{{Space: "urn:x-planner", Local: "settings"}}); err != nil {
		t.Fatalf("remove dead prop: %v", err)
	}
	if props, err := store.GetDeadProps(ctx, user, path); err != nil || len(props) != 0 {
		t.Fatalf("dead props after remove = %+v err=%v", props, err)
	}

	if err := store.DeleteCollection(ctx, user, KindCalendar, "c1"); err != nil {
		t.Fatalf("DeleteCollection: %v", err)
	}
	if _, err := store.GetCollection(ctx, user, KindCalendar, "c1"); err != ErrNotFound {
		t.Fatalf("GetCollection after delete err = %v", err)
	}
	if tombs, err := store.ListTombstonesSince(ctx, user, KindCalendar, "c1", 0); err != nil || len(tombs) != 0 {
		t.Fatalf("tombstones after collection delete = %+v err=%v", tombs, err)
	}
	put2 := Collection{User: user, Kind: KindCalendar, ID: "c2", Components: "VEVENT"}
	if err := store.CreateCollection(ctx, put2); err != nil {
		t.Fatalf("CreateCollection c2: %v", err)
	}
	if err := store.PutObject(ctx, user, KindCalendar, "c2", "x.ics", "ux", "etag", time.Now().UTC(), []byte("x")); err != nil {
		t.Fatalf("PutObject c2: %v", err)
	}
	if err := store.DeleteCollection(ctx, user, KindCalendar, "c2"); err != nil {
		t.Fatalf("DeleteCollection c2: %v", err)
	}
	if objs, err := store.ListObjects(ctx, user, KindCalendar, "c2"); err != nil || len(objs) != 0 {
		t.Fatalf("objects after collection delete = %+v err=%v", objs, err)
	}
	if _, err := store.GetObject(ctx, user, KindCalendar, "c2", "x.ics"); err != ErrNotFound {
		t.Fatalf("deleted collection object err = %v", err)
	}
}

func TestStoreConcurrentPuts(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("cc%d", time.Now().UnixNano())
	if err := store.CreateCollection(ctx, Collection{User: user, Kind: KindCalendar, ID: "c1", Components: "VEVENT"}); err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	const workers = 8
	const perWorker = 5
	var wg sync.WaitGroup
	errs := make(chan error, workers*perWorker)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				res := fmt.Sprintf("w%d-%d.ics", w, i)
				uid := fmt.Sprintf("uid-w%d-%d", w, i)
				if err := store.PutObject(ctx, user, KindCalendar, "c1", res, uid, "etag", time.Now().UTC(), []byte("data-"+res)); err != nil {
					errs <- fmt.Errorf("%s: %w", res, err)
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent put: %v", err)
	}
	objs, err := store.ListObjects(ctx, user, KindCalendar, "c1")
	if err != nil {
		t.Fatalf("ListObjects: %v", err)
	}
	if len(objs) != workers*perWorker {
		t.Fatalf("objects = %d, want %d", len(objs), workers*perWorker)
	}
	c, err := store.GetCollection(ctx, user, KindCalendar, "c1")
	if err != nil {
		t.Fatalf("GetCollection: %v", err)
	}
	if c.Ctag != 1+workers*perWorker {
		t.Fatalf("ctag = %d, want %d", c.Ctag, 1+workers*perWorker)
	}
	seen := map[string]bool{}
	for _, o := range objs {
		if seen[o.UID] {
			t.Fatalf("duplicate uid %q", o.UID)
		}
		seen[o.UID] = true
	}
}
