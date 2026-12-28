package planner

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/emersion/go-vcard"
	"github.com/emersion/go-webdav"
	"github.com/emersion/go-webdav/caldav"
	"github.com/emersion/go-webdav/carddav"

	"github.com/sangtd05/planner/internal/store"
)

const cardPrefix = "/carddav"

type cardBackend struct {
	store *store.Store
}

func parseCardDAVPath(p, user string) (davPath, bool) {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) < 4 || len(parts) > 5 || parts[0] != "carddav" || parts[2] != "addressbooks" {
		return davPath{}, false
	}
	if parts[1] != user || !validSegment(parts[3]) {
		return davPath{}, false
	}
	out := davPath{user: user, collID: parts[3]}
	if len(parts) == 5 {
		if !validResource(parts[4]) {
			return davPath{}, false
		}
		out.resource = parts[4]
	}
	return out, true
}

func cardPrincipalPath(user string) string { return cardPrefix + "/" + user + "/" }
func cardHomePath(user string) string      { return cardPrefix + "/" + user + "/addressbooks/" }
func cardCollPath(user, id string) string {
	return cardPrefix + "/" + user + "/addressbooks/" + id + "/"
}

func (b *cardBackend) CurrentUserPrincipal(ctx context.Context) (string, error) {
	user := userFromContext(ctx)
	if user == "" {
		return "", webdav.NewHTTPError(401, errors.New("no user"))
	}
	return cardPrincipalPath(user), nil
}

func (b *cardBackend) AddressBookHomeSetPath(ctx context.Context) (string, error) {
	user := userFromContext(ctx)
	if user == "" {
		return "", webdav.NewHTTPError(401, errors.New("no user"))
	}
	return cardHomePath(user), nil
}

func (b *cardBackend) addressBookFromCollection(c store.Collection) carddav.AddressBook {
	return carddav.AddressBook{
		Path:        cardCollPath(c.User, c.ID),
		Name:        c.Name,
		Description: c.Description,
	}
}

func (b *cardBackend) ListAddressBooks(ctx context.Context) ([]carddav.AddressBook, error) {
	user := userFromContext(ctx)
	colls, err := b.store.ListCollections(ctx, user, store.KindAddressbook)
	if err != nil {
		return nil, err
	}
	out := make([]carddav.AddressBook, 0, len(colls))
	for _, c := range colls {
		out = append(out, b.addressBookFromCollection(c))
	}
	return out, nil
}

func (b *cardBackend) GetAddressBook(ctx context.Context, path string) (*carddav.AddressBook, error) {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource != "" {
		return nil, webdav.NewHTTPError(404, store.ErrNotFound)
	}
	c, err := b.store.GetCollection(ctx, user, store.KindAddressbook, dp.collID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, webdav.NewHTTPError(404, store.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	ab := b.addressBookFromCollection(*c)
	return &ab, nil
}

func (b *cardBackend) CreateAddressBook(ctx context.Context, addressBook *carddav.AddressBook) error {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(addressBook.Path, user)
	if !ok || dp.resource != "" {
		return webdav.NewHTTPError(403, errors.New("invalid address book path"))
	}
	name := addressBook.Name
	if name == "" {
		name = dp.collID
	}
	err := b.store.CreateCollection(ctx, store.Collection{
		User:        user,
		Kind:        store.KindAddressbook,
		ID:          dp.collID,
		Name:        name,
		Description: addressBook.Description,
	})
	if errors.Is(err, store.ErrExists) {
		return webdav.NewHTTPError(405, err)
	}
	return err
}

func (b *cardBackend) DeleteAddressBook(ctx context.Context, path string) error {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource != "" {
		return webdav.NewHTTPError(404, store.ErrNotFound)
	}
	err := b.store.DeleteCollection(ctx, user, store.KindAddressbook, dp.collID)
	if errors.Is(err, store.ErrNotFound) {
		return webdav.NewHTTPError(404, store.ErrNotFound)
	}
	return err
}

func decodeAddressObject(row store.Object, path string) (*carddav.AddressObject, error) {
	card, err := vcard.NewDecoder(bytes.NewReader(row.Data)).Decode()
	if err != nil {
		return nil, err
	}
	return &carddav.AddressObject{
		Path:          path,
		ModTime:       row.ModTime,
		ContentLength: int64(len(row.Data)),
		ETag:          row.ETag,
		Card:          card,
	}, nil
}

func (b *cardBackend) GetAddressObject(ctx context.Context, path string, req *carddav.AddressDataRequest) (*carddav.AddressObject, error) {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource == "" {
		return nil, webdav.NewHTTPError(404, store.ErrNotFound)
	}
	row, err := b.store.GetObject(ctx, user, store.KindAddressbook, dp.collID, dp.resource)
	if errors.Is(err, store.ErrNotFound) {
		return nil, webdav.NewHTTPError(404, store.ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	return decodeAddressObject(*row, path)
}

func (b *cardBackend) ListAddressObjects(ctx context.Context, path string, req *carddav.AddressDataRequest) ([]carddav.AddressObject, error) {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource != "" {
		return nil, webdav.NewHTTPError(404, store.ErrNotFound)
	}
	if _, err := b.store.GetCollection(ctx, user, store.KindAddressbook, dp.collID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, webdav.NewHTTPError(404, store.ErrNotFound)
		}
		return nil, err
	}
	rows, err := b.store.ListObjects(ctx, user, store.KindAddressbook, dp.collID)
	if err != nil {
		return nil, err
	}
	base := cardCollPath(user, dp.collID)
	out := make([]carddav.AddressObject, 0, len(rows))
	for _, row := range rows {
		ao, err := decodeAddressObject(row, base+row.Resource)
		if err != nil {
			continue
		}
		out = append(out, *ao)
	}
	return out, nil
}

func (b *cardBackend) QueryAddressObjects(ctx context.Context, path string, query *carddav.AddressBookQuery) ([]carddav.AddressObject, error) {
	all, err := b.ListAddressObjects(ctx, path, nil)
	if err != nil {
		return nil, err
	}
	if query == nil {
		return all, nil
	}
	out := make([]carddav.AddressObject, 0, len(all))
	for i := range all {
		if !matchAddressQuery(all[i].Card, query) {
			continue
		}
		out = append(out, all[i])
		if query.Limit > 0 && len(out) >= query.Limit {
			break
		}
	}
	return out, nil
}

func (b *cardBackend) PutAddressObject(ctx context.Context, path string, card vcard.Card, opts *carddav.PutAddressObjectOptions) (*carddav.AddressObject, error) {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource == "" {
		return nil, webdav.NewHTTPError(403, errors.New("invalid address object path"))
	}
	if _, err := b.store.GetCollection(ctx, user, store.KindAddressbook, dp.collID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, webdav.NewHTTPError(404, store.ErrNotFound)
		}
		return nil, err
	}
	uid := card.Value(vcard.FieldUID)
	if uid == "" {
		return nil, webdav.NewHTTPError(400, errors.New("vcard has no UID"))
	}

	var caldavOpts *caldav.PutCalendarObjectOptions
	if opts != nil {
		caldavOpts = &caldav.PutCalendarObjectOptions{IfMatch: opts.IfMatch, IfNoneMatch: opts.IfNoneMatch}
	}
	var existing *store.Object
	var err error
	existing, err = b.store.GetObject(ctx, user, store.KindAddressbook, dp.collID, dp.resource)
	if errors.Is(err, store.ErrNotFound) {
		existing = nil
	} else if err != nil {
		return nil, err
	}
	if !checkObjectPreconditions(existing, caldavOpts) {
		return nil, webdav.NewHTTPError(412, errors.New("precondition failed"))
	}
	conflict, err := b.store.UIDConflict(ctx, user, store.KindAddressbook, dp.collID, uid, dp.resource)
	if err != nil {
		return nil, err
	}
	if conflict {
		return nil, webdav.NewHTTPError(409, errors.New("uid conflict"))
	}

	var buf bytes.Buffer
	if err := vcard.NewEncoder(&buf).Encode(card); err != nil {
		return nil, webdav.NewHTTPError(400, err)
	}
	data := buf.Bytes()
	etag := sha256Hex(data)
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := b.store.PutObject(ctx, user, store.KindAddressbook, dp.collID, dp.resource, uid, etag, now, data); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, webdav.NewHTTPError(404, store.ErrNotFound)
		}
		return nil, err
	}
	return &carddav.AddressObject{
		Path:          path,
		ModTime:       now,
		ContentLength: int64(len(data)),
		ETag:          etag,
		Card:          card,
	}, nil
}

func (b *cardBackend) DeleteAddressObject(ctx context.Context, path string) error {
	user := userFromContext(ctx)
	dp, ok := parseCardDAVPath(path, user)
	if !ok || dp.resource == "" {
		return webdav.NewHTTPError(404, store.ErrNotFound)
	}
	err := b.store.DeleteObject(ctx, user, store.KindAddressbook, dp.collID, dp.resource)
	if errors.Is(err, store.ErrNotFound) {
		return webdav.NewHTTPError(404, store.ErrNotFound)
	}
	return err
}
