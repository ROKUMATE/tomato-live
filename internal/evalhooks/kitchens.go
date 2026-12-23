package evalhooks

import "github.com/ROKUMATE/tomato-live/internal/menu"

type kitchen struct {
	name string
	menu menu.Menu
}

// kitchens are the restaurants to choose from. Prices are in paise.
var kitchens = []kitchen{
	{"Dosa Corner", menu.Menu{
		{Name: "Masala Dosa", Price: 120_00}, {Name: "Idli Sambar", Price: 70_00}, {Name: "Medu Vada", Price: 80_00},
		{Name: "Rava Onion Dosa", Price: 140_00}, {Name: "Filter Coffee", Price: 40_00},
	}},
	{"Biryani House", menu.Menu{
		{Name: "Chicken Biryani", Price: 260_00}, {Name: "Mutton Biryani", Price: 340_00}, {Name: "Veg Biryani", Price: 200_00},
		{Name: "Chicken 65", Price: 220_00}, {Name: "Mirchi Ka Salan", Price: 60_00},
	}},
	{"Punjab Tadka", menu.Menu{
		{Name: "Paneer Butter Masala", Price: 240_00}, {Name: "Dal Makhani", Price: 210_00}, {Name: "Butter Naan", Price: 45_00},
		{Name: "Jeera Rice", Price: 130_00}, {Name: "Sweet Lassi", Price: 80_00},
	}},
	{"Wok Street", menu.Menu{
		{Name: "Veg Hakka Noodles", Price: 180_00}, {Name: "Chilli Paneer", Price: 220_00}, {Name: "Chicken Fried Rice", Price: 210_00},
		{Name: "Veg Momos", Price: 120_00},
	}},
	{"Pizza Tomato", menu.Menu{
		{Name: "Margherita", Price: 249_00}, {Name: "Farmhouse", Price: 399_00}, {Name: "Garlic Bread", Price: 129_00},
		{Name: "Choco Lava Cake", Price: 109_50},
	}},
	{"Chaat Junction", menu.Menu{
		{Name: "Pani Puri", Price: 60_00}, {Name: "Pav Bhaji", Price: 140_00}, {Name: "Samosa Chaat", Price: 90_00},
		{Name: "Masala Chai", Price: 25_00},
	}},
}
