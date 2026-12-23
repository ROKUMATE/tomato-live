// Package menu is the format of restaurants.menu.
package menu

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ROKUMATE/tomato-live/internal/platform/money"
)

// Item is one dish. Its id is unique within its menu only.
type Item struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Price money.Money `json:"price"`
}

// Menu is what a restaurant sells.
type Menu []Item

// Decode reads restaurants.menu.
func Decode(b []byte) (Menu, error) {
	m := Menu{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("decode menu: %w", err)
	}
	return m, nil
}

// Encode numbers the items m1, m2 and so on, and returns the value to store.
func (m Menu) Encode() ([]byte, error) {
	numbered := make(Menu, len(m))
	for i, item := range m {
		item.ID = fmt.Sprintf("m%d", i+1)
		numbered[i] = item
	}
	return json.Marshal(numbered)
}

// ByID returns the item with this id.
func (m Menu) ByID(id string) (Item, bool) {
	for _, item := range m {
		if item.ID == id {
			return item, true
		}
	}
	return Item{}, false
}

// ByName returns the item with this name, in any case.
func (m Menu) ByName(name string) (Item, bool) {
	for _, item := range m {
		if strings.EqualFold(item.Name, name) {
			return item, true
		}
	}
	return Item{}, false
}
