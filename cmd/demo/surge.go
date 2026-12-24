package main

import "time"

func surge(d *demo) {
	const (
		capacity = 5
		orders   = 10
		measured = 5 * time.Second // the server counts every 2s
	)
	d.actors(4, capacity)
	far, arriving := d.riders[0], d.riders[1:]

	first := d.ready(d.near.north(1500))
	kitchen := first.Pickup
	d.step("One order waits. The only rider is 10 km away, and the normal limit is 8 km.")
	d.ping(far, kitchen.north(10_000))
	who, _ := d.waitForOffer(nil, measured, far)
	d.check(who < 0, "one order without a rider is no surge: the rider is not asked")

	d.step("%d more orders become READY at the same restaurant.", orders-1)
	for range orders - 1 {
		d.ready(d.near.north(1500))
	}
	who, f := d.waitForOffer(nil, 20*time.Second, far)
	if who < 0 {
		d.stop("the rider 10 km away was not asked. Is SURGE off on this server?")
	}
	d.check(f.Surge && f.DistanceM > 8000, "surge: now the rider %.1f km away gets an offer.\nIt says surge: %t, surge_ratio: %.1f waiting orders for each free slot nearby",
		float64(f.DistanceM)/1000, f.Surge, f.SurgeRatio)

	d.step("%d riders with %d slots each arrive at the restaurant.", len(arriving), capacity)
	for i, r := range arriving {
		d.ping(r, kitchen.north(float64(100+50*i)))
	}
	who, _ = d.waitForOffer(nil, soon, arriving...)
	d.check(who >= 0, "the waiting orders go to them")
	time.Sleep(measured)
	last := d.ready(d.near.north(1500))
	who, f = d.waitForOffer(&last, soon, arriving...)
	d.check(who >= 0 && !f.Surge && f.SurgeRatio < 1.5, "the surge is over. A new order goes to a rider %d m away:\nsurge: %t, surge_ratio: %.1f", f.DistanceM, f.Surge, f.SurgeRatio)
	d.say("\nAdmins see every cell of the map at GET /api/ops/surge.")
}
