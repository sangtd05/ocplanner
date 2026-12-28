package main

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
	c := Collection{User: user, Kind: kindCalendar, ID: "default", Name: "Reopen", Description: "", Color: "", Components: "VEVENT,VTODO"}
	if err := store.createCollection(ctx, c); err != nil {
		t.Fatalf("createCollection: %v", err)
	}
	cfg := testDBConfig(t)
	again, err := openStore(ctx, cfg.Driver, cfg.DSN)
	if err != nil {
		t.Fatalf("second openStore on existing schema: %v", err)
	}
	defer again.Close()
	if got, err := again.getCollection(ctx, user, kindCalendar, "default"); err != nil || got.Name != "Reopen" {
		t.Fatalf("collection after reopen = %+v err=%v", got, err)
	}
}

func TestStoreRoundTripData(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("rt%d", time.Now().UnixNano())
	c := Collection{
		User: user, Kind: kindCalendar, ID: "c1",
		Name: "Lịch làm việc", Description: "Mô tả có tiếng Việt", Color: "#aabbcc", Components: "VEVENT,VTODO",
	}
	if err := store.createCollection(ctx, c); err != nil {
		t.Fatalf("createCollection: %v", err)
	}
	if err := store.createCollection(ctx, c); err != errExists {
		t.Fatalf("duplicate createCollection err = %v, want errExists", err)
	}
	got, err := store.getCollection(ctx, user, kindCalendar, "c1")
	if err != nil {
		t.Fatalf("getCollection: %v", err)
	}
	if got.Name != c.Name || got.Description != c.Description || got.Color != c.Color || got.Components != c.Components || got.Ctag != 1 {
		t.Fatalf("collection round trip mismatch: %+v", got)
	}

	blob := bytes.Repeat([]byte("ăâêôơưđ Vietnamese payload \x00\xff"), 4096)
	mod := time.Date(2026, 12, 28, 10, 11, 12, 123456000, time.UTC)
	if err := store.putObject(ctx, user, kindCalendar, "c1", "big.ics", "uid-big", strings.Repeat("a", 64), mod, blob); err != nil {
		t.Fatalf("putObject: %v", err)
	}
	obj, err := store.getObject(ctx, user, kindCalendar, "c1", "big.ics")
	if err != nil {
		t.Fatalf("getObject: %v", err)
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

	list, err := store.listCollections(ctx, user, kindCalendar)
	if err != nil || len(list) != 1 || list[0].ID != "c1" {
		t.Fatalf("listCollections = %+v err=%v", list, err)
	}
	objs, err := store.listObjects(ctx, user, kindCalendar, "c1")
	if err != nil || len(objs) != 1 || objs[0].Resource != "big.ics" {
		t.Fatalf("listObjects = %+v err=%v", objs, err)
	}

	if conflict, err := store.uidConflict(ctx, user, kindCalendar, "c1", "uid-big", "other.ics"); err != nil || !conflict {
		t.Fatalf("uidConflict = %v err=%v", conflict, err)
	}
	if conflict, err := store.uidConflict(ctx, user, kindCalendar, "c1", "uid-big", "big.ics"); err != nil || conflict {
		t.Fatalf("uidConflict self = %v err=%v", conflict, err)
	}

	if err := store.updateCollection(ctx, Collection{User: user, Kind: kindCalendar, ID: "c1", Name: "Đổi tên"}); err != nil {
		t.Fatalf("updateCollection: %v", err)
	}
	got, _ = store.getCollection(ctx, user, kindCalendar, "c1")
	if got.Ctag != 3 || got.Name != "Đổi tên" {
		t.Fatalf("after update ctag=%d name=%q", got.Ctag, got.Name)
	}
}

func TestStoreTombstoneAndDeadPropsUpsert(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("td%d", time.Now().UnixNano())
	if err := store.createCollection(ctx, Collection{User: user, Kind: kindCalendar, ID: "c1", Components: "VEVENT"}); err != nil {
		t.Fatalf("createCollection: %v", err)
	}
	put := func() {
		t.Helper()
		if err := store.putObject(ctx, user, kindCalendar, "c1", "e.ics", "u1", "etag", time.Now().UTC(), []byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n")); err != nil {
			t.Fatalf("putObject: %v", err)
		}
	}
	put()
	if err := store.deleteObject(ctx, user, kindCalendar, "c1", "e.ics"); err != nil {
		t.Fatalf("deleteObject: %v", err)
	}
	if err := store.deleteObject(ctx, user, kindCalendar, "c1", "e.ics"); err != errNotFound {
		t.Fatalf("second delete err = %v, want errNotFound", err)
	}
	puts, err := store.listObjectsSince(ctx, user, kindCalendar, "c1", 0)
	if err != nil || len(puts) != 0 {
		t.Fatalf("listObjectsSince after delete = %+v err=%v", puts, err)
	}
	tombs, err := store.listTombstonesSince(ctx, user, kindCalendar, "c1", 0)
	if err != nil || len(tombs) != 1 || tombs[0] != "e.ics" {
		t.Fatalf("tombstones = %+v err=%v", tombs, err)
	}
	put()
	if tombs, err := store.listTombstonesSince(ctx, user, kindCalendar, "c1", 0); err != nil || len(tombs) != 0 {
		t.Fatalf("tombstones after re-put = %+v err=%v", tombs, err)
	}
	if err := store.deleteObject(ctx, user, kindCalendar, "c1", "e.ics"); err != nil {
		t.Fatalf("delete after re-put: %v", err)
	}
	if tombstones, err := store.listTombstonesSince(ctx, user, kindCalendar, "c1", 0); err != nil || len(tombstones) != 1 {
		t.Fatalf("tombstone upsert after re-put = %+v err=%v", tombstones, err)
	}
	objs, err := store.listObjectsSince(ctx, user, kindCalendar, "c1", 0)
	if err != nil || len(objs) != 0 {
		t.Fatalf("object still listed after delete = %+v err=%v", objs, err)
	}

	path := "/caldav/" + user + "/"
	sets := []deadProp{{Space: "urn:x-planner", Local: "settings", Raw: `{"a":1}`}}
	if err := store.setDeadProps(ctx, user, path, sets, nil); err != nil {
		t.Fatalf("setDeadProps: %v", err)
	}
	sets[0].Raw = `{"a":2,"b":"tiếng Việt"}`
	if err := store.setDeadProps(ctx, user, path, sets, nil); err != nil {
		t.Fatalf("setDeadProps overwrite: %v", err)
	}
	props, err := store.getDeadProps(ctx, user, path)
	if err != nil || len(props) != 1 || props[0].Raw != sets[0].Raw {
		t.Fatalf("dead props = %+v err=%v", props, err)
	}
	if err := store.setDeadProps(ctx, user, path, nil, []deadPropKey{{Space: "urn:x-planner", Local: "settings"}}); err != nil {
		t.Fatalf("remove dead prop: %v", err)
	}
	if props, err := store.getDeadProps(ctx, user, path); err != nil || len(props) != 0 {
		t.Fatalf("dead props after remove = %+v err=%v", props, err)
	}

	if err := store.deleteCollection(ctx, user, kindCalendar, "c1"); err != nil {
		t.Fatalf("deleteCollection: %v", err)
	}
	if _, err := store.getCollection(ctx, user, kindCalendar, "c1"); err != errNotFound {
		t.Fatalf("getCollection after delete err = %v", err)
	}
	if tombs, err := store.listTombstonesSince(ctx, user, kindCalendar, "c1", 0); err != nil || len(tombs) != 0 {
		t.Fatalf("tombstones after collection delete = %+v err=%v", tombs, err)
	}
	put2 := Collection{User: user, Kind: kindCalendar, ID: "c2", Components: "VEVENT"}
	if err := store.createCollection(ctx, put2); err != nil {
		t.Fatalf("createCollection c2: %v", err)
	}
	if err := store.putObject(ctx, user, kindCalendar, "c2", "x.ics", "ux", "etag", time.Now().UTC(), []byte("x")); err != nil {
		t.Fatalf("putObject c2: %v", err)
	}
	if err := store.deleteCollection(ctx, user, kindCalendar, "c2"); err != nil {
		t.Fatalf("deleteCollection c2: %v", err)
	}
	if objs, err := store.listObjects(ctx, user, kindCalendar, "c2"); err != nil || len(objs) != 0 {
		t.Fatalf("objects after collection delete = %+v err=%v", objs, err)
	}
	if _, err := store.getObject(ctx, user, kindCalendar, "c2", "x.ics"); err != errNotFound {
		t.Fatalf("deleted collection object err = %v", err)
	}
}

func TestStoreConcurrentPuts(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	user := fmt.Sprintf("cc%d", time.Now().UnixNano())
	if err := store.createCollection(ctx, Collection{User: user, Kind: kindCalendar, ID: "c1", Components: "VEVENT"}); err != nil {
		t.Fatalf("createCollection: %v", err)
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
				if err := store.putObject(ctx, user, kindCalendar, "c1", res, uid, "etag", time.Now().UTC(), []byte("data-"+res)); err != nil {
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
	objs, err := store.listObjects(ctx, user, kindCalendar, "c1")
	if err != nil {
		t.Fatalf("listObjects: %v", err)
	}
	if len(objs) != workers*perWorker {
		t.Fatalf("objects = %d, want %d", len(objs), workers*perWorker)
	}
	c, err := store.getCollection(ctx, user, kindCalendar, "c1")
	if err != nil {
		t.Fatalf("getCollection: %v", err)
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
