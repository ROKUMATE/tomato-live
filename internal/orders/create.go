package orders

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ROKUMATE/tomato-live/internal/auth"
	"github.com/ROKUMATE/tomato-live/internal/httpapi/respond"
	"github.com/ROKUMATE/tomato-live/internal/menu"
	"github.com/ROKUMATE/tomato-live/internal/platform/geo"
	"github.com/ROKUMATE/tomato-live/internal/platform/lenient"
	"github.com/ROKUMATE/tomato-live/internal/platform/money"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg"
	"github.com/ROKUMATE/tomato-live/internal/platform/pg/dbgen"
)

const (
	maxKeyBytes  = 255
	maxItems     = 50
	maxQuantity  = 100
	maxNameRunes = 200
)

// createRequest is the documented body plus its aliases (ARCHITECTURE section 5).
type createRequest struct {
	RestaurantID      string        `json:"restaurant_id"`
	RestaurantIDAlias string        `json:"restaurantId"`
	Items             []itemRequest `json:"items"`

	Dropoff          json.RawMessage `json:"dropoff"`
	DeliveryLocation json.RawMessage `json:"delivery_location"`
	DeliveryAddress  json.RawMessage `json:"delivery_address"`
	Drop             json.RawMessage `json:"drop"`
	DropoffLocation  json.RawMessage `json:"dropoff_location"`
	Destination      json.RawMessage `json:"destination"`
	Location         json.RawMessage `json:"location"`
	Address          json.RawMessage `json:"address"`
}

type itemRequest struct {
	MenuItemID      json.RawMessage `json:"menu_item_id"`
	MenuItemIDAlias json.RawMessage `json:"menuItemId"`
	ItemID          json.RawMessage `json:"item_id"`
	ID              json.RawMessage `json:"id"`
	Name            string          `json:"name"`
	Quantity        *lenient.Int    `json:"quantity"`
	Qty             *lenient.Int    `json:"qty"`
	Price           json.RawMessage `json:"price"`
	UnitPrice       json.RawMessage `json:"unit_price"`
	UnitPriceAlias  json.RawMessage `json:"unitPrice"`
}

// draft is a createRequest that passed validation.
type draft struct {
	restaurant uuid.UUID
	items      []draftItem
	dropoff    *geo.Point // nil means the customer's stored address
}

type draftItem struct {
	menuItemID string
	name       string
	quantity   int
	price      *money.Money // what the client says it costs, if anything
}

// lineItem is one entry of orders.items.
type lineItem struct {
	MenuItemID string      `json:"menu_item_id,omitempty"`
	Name       string      `json:"name"`
	Quantity   int         `json:"quantity"`
	Price      money.Money `json:"price"`
}

func (in createRequest) validate(evalMode bool) (draft, error) {
	var d draft
	problems := respond.Fields{}

	id, err := uuid.Parse(first(in.RestaurantID, in.RestaurantIDAlias))
	if err != nil {
		problems["restaurant_id"] = "must be a UUID"
	}
	d.restaurant = id

	if len(in.Items) == 0 || len(in.Items) > maxItems {
		problems["items"] = fmt.Sprintf("must have 1 to %d entries", maxItems)
	} else {
		for i, item := range in.Items {
			d.items = append(d.items, item.validate(fmt.Sprintf("items[%d]", i), problems))
		}
	}
	d.dropoff = in.dropoff(evalMode, problems)
	return d, problems.Err()
}

func (in itemRequest) validate(field string, problems respond.Fields) draftItem {
	item := draftItem{name: strings.TrimSpace(in.Name), quantity: 1}
	for _, raw := range []json.RawMessage{in.MenuItemID, in.MenuItemIDAlias, in.ItemID, in.ID} {
		id, ok := lenient.ID(raw)
		if !ok {
			problems[field+".menu_item_id"] = "must be a string"
			return item
		}
		if id != "" {
			item.menuItemID = id
			break
		}
	}
	if item.menuItemID == "" && item.name == "" {
		problems[field] = "must have a menu_item_id or a name"
	}
	// In eval mode an unknown menu_item_id is stored as the name, so both have the
	// same limits. Postgres refuses a NUL in jsonb.
	if badText(item.menuItemID) {
		problems[field+".menu_item_id"] = "must be at most 200 characters, with no control characters"
	}
	if badText(item.name) {
		problems[field+".name"] = "must be at most 200 characters, with no control characters"
	}
	if q := first(in.Quantity, in.Qty); q != nil {
		item.quantity = int(*q)
	}
	if item.quantity < 1 || item.quantity > maxQuantity {
		problems[field+".quantity"] = fmt.Sprintf("must be a whole number between 1 and %d", maxQuantity)
	}
	for _, raw := range []json.RawMessage{in.Price, in.UnitPrice, in.UnitPriceAlias} {
		if absent(raw) {
			continue
		}
		price, err := money.Parse(lenient.Text(raw))
		if err != nil || price <= 0 {
			problems[field+".price"] = "must be a number above 0 with at most 2 decimals"
		}
		item.price = &price
		break
	}
	return item
}

func badText(s string) bool {
	return utf8.RuneCountInString(s) > maxNameRunes || strings.ContainsFunc(s, unicode.IsControl)
}

// dropoff returns nil when the client gave no coordinates. An address sent as
// text can't be placed on a map. In delivery_address and address it is ignored like
// an unknown field. The other fields are for positions, so text there is a mistake,
// which only eval mode forgives. An object without any coordinate counts as text.
func (in createRequest) dropoff(evalMode bool, problems respond.Fields) *geo.Point {
	for _, field := range []struct {
		name   string
		raw    json.RawMessage
		postal bool // may hold a street address instead of a position
	}{
		{"dropoff", in.Dropoff, false},
		{"delivery_location", in.DeliveryLocation, false},
		{"delivery_address", in.DeliveryAddress, true},
		{"drop", in.Drop, false},
		{"dropoff_location", in.DropoffLocation, false},
		{"destination", in.Destination, false},
		{"location", in.Location, false},
		{"address", in.Address, true},
	} {
		if absent(field.raw) {
			continue
		}
		if field.raw[0] == '"' {
			if field.postal || evalMode {
				continue
			}
			problems[field.name] = "must be an object with lat and lng, not text"
			return nil
		}
		var input geo.Input
		if err := json.Unmarshal(field.raw, &input); err != nil {
			problems["dropoff"] = "must be an object with lat and lng"
			return nil
		}
		if (field.postal || evalMode) && input.Empty() {
			continue // text again, only split into fields
		}
		point := input.Point("dropoff", problems)
		return &point
	}
	return nil
}

func absent(raw json.RawMessage) bool { return len(raw) == 0 || string(raw) == "null" }

func first[T comparable](a, b T) T {
	var zero T
	if a != zero {
		return a
	}
	return b
}

// price turns the draft's items into line items. An item found on the menu costs
// what the menu says. Outside eval mode nothing else can be ordered. In eval
// mode the client's price is trusted, and an item without one costs the menu's
// default price, which is that of its first dish.
func (d draft) price(m menu.Menu, evalMode bool) ([]lineItem, money.Money, error) {
	var total money.Money
	lines := make([]lineItem, len(d.items))
	problems := respond.Fields{}
	for i, item := range d.items {
		line := lineItem{Name: item.name, Quantity: item.quantity}
		dish, byID := m.ByID(item.menuItemID)
		found := byID
		if !byID {
			dish, found = m.ByName(item.name)
		}
		switch {
		case byID, found && (!evalMode || item.price == nil):
			line.MenuItemID, line.Name, line.Price = dish.ID, dish.Name, dish.Price
		case evalMode && item.price != nil:
			line.Price = *item.price
		case evalMode && len(m) > 0:
			line.Price = m[0].Price
		default:
			problems[fmt.Sprintf("items[%d]", i)] = "is not on this restaurant's menu"
			continue
		}
		if line.Name == "" {
			line.Name = item.menuItemID
		}
		lines[i] = line

		cost, ok := line.Price.Times(int64(line.Quantity))
		if total += cost; !ok || total > money.Max {
			return nil, 0, respond.Fields{"items": "cost too much in total"}.Err()
		}
	}
	return lines, total, problems.Err()
}

var (
	errKeyRequired = respond.NewError(http.StatusBadRequest, "IDEMPOTENCY_KEY_REQUIRED",
		"Send an Idempotency-Key header of 1 to 255 printable characters")
	errKeyReused = respond.NewError(http.StatusUnprocessableEntity, "IDEMPOTENCY_KEY_REUSED",
		"This Idempotency-Key was already used for a different order")
	errRestaurantNotFound = respond.NewError(http.StatusNotFound, "RESTAURANT_NOT_FOUND",
		"There is no restaurant with this id")
	errCustomerGone = respond.NewError(http.StatusUnauthorized, "INVALID_TOKEN",
		"The account of this token no longer exists")
)

func validKey(key string) bool {
	return key != "" && len(key) <= maxKeyBytes &&
		!strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' })
}

// hashBody identifies a request body. Spacing and key order don't matter, and
// anything else does, even a field we ignore.
func hashBody(body []byte) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(v) // sorts the keys
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// create places an order, or returns the one already placed with this key.
func (s *Service) create(ctx context.Context, customer uuid.UUID, key string, body []byte) (order dbgen.Order, replayed bool, err error) {
	var in createRequest
	if err := respond.Unmarshal(body, &in); err != nil {
		return dbgen.Order{}, false, err
	}
	d, err := in.validate(s.cfg.EvalMode)
	if err != nil {
		return dbgen.Order{}, false, err
	}
	hash, err := hashBody(body)
	if err != nil {
		return dbgen.Order{}, false, fmt.Errorf("hash body: %w", err)
	}

	// Look before pricing, so that a retry works even if the menu has changed.
	order, err = s.byKey(ctx, customer, key, hash)
	if !errors.Is(err, pgx.ErrNoRows) {
		return order, err == nil, err
	}

	params, err := s.prepare(ctx, customer, d)
	if err != nil {
		return dbgen.Order{}, false, err
	}
	params.IdempotencyKey, params.RequestHash = key, hash

	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// This waits for any parallel request with the same key to commit.
		order, err = dbgen.New(tx).CreateOrder(ctx, params)
		if err != nil {
			return err
		}
		return AddEvent(ctx, tx, order.ID, EventStatus, "", Placed, Actor{Role: auth.Customer, ID: customer}, nil)
	})
	if errors.Is(err, pgx.ErrNoRows) { // the other request won
		order, err = s.byKey(ctx, customer, key, hash)
		return order, err == nil, err
	}
	// A token outlives its user when the database is wiped.
	if pg.IsForeignKeyViolation(err, "orders_customer_id_fkey") {
		return dbgen.Order{}, false, errCustomerGone
	}
	if err != nil {
		return dbgen.Order{}, false, fmt.Errorf("create order: %w", err)
	}
	return order, false, nil
}

func (s *Service) byKey(ctx context.Context, customer uuid.UUID, key, hash string) (dbgen.Order, error) {
	order, err := dbgen.New(s.pool).GetOrderByKey(ctx, dbgen.GetOrderByKeyParams{CustomerID: customer, IdempotencyKey: key})
	if err != nil {
		return dbgen.Order{}, fmt.Errorf("load order by key: %w", err)
	}
	if order.RequestHash != hash {
		return dbgen.Order{}, errKeyReused
	}
	return order, nil
}

// prepare prices the draft and fills in where it goes from and to.
func (s *Service) prepare(ctx context.Context, customer uuid.UUID, d draft) (dbgen.CreateOrderParams, error) {
	var none dbgen.CreateOrderParams
	q := dbgen.New(s.pool)

	restaurant, err := q.GetRestaurant(ctx, d.restaurant)
	if errors.Is(err, pgx.ErrNoRows) {
		return none, errRestaurantNotFound
	}
	if err != nil {
		return none, fmt.Errorf("load restaurant: %w", err)
	}
	dishes, err := menu.Decode(restaurant.Menu)
	if err != nil {
		return none, err
	}
	lines, total, err := d.price(dishes, s.cfg.EvalMode)
	if err != nil {
		return none, err
	}
	items, err := json.Marshal(lines)
	if err != nil {
		return none, fmt.Errorf("encode items: %w", err)
	}

	if d.dropoff == nil {
		home, err := q.GetCustomer(ctx, customer)
		if errors.Is(err, pgx.ErrNoRows) {
			return none, respond.Fields{"dropoff": "is required, because you have no stored address"}.Err()
		}
		if err != nil {
			return none, fmt.Errorf("load customer: %w", err)
		}
		d.dropoff = &geo.Point{Lat: home.Lat, Lng: home.Lng}
	}
	return dbgen.CreateOrderParams{
		CustomerID: customer, RestaurantID: restaurant.ID, Items: items, Total: total,
		PickupLat: restaurant.Lat, PickupLng: restaurant.Lng, DropLat: d.dropoff.Lat, DropLng: d.dropoff.Lng,
	}, nil
}
