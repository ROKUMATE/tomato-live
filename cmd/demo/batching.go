package main

import "time"

const soon = 10 * time.Second

func batching(d *demo) {
	d.actors(2, 2)
	names, riders := []string{"Asha", "Ben"}, d.riders
	asha, ben := riders[0], riders[1]

	d.step("Asha is 400 m from the restaurant, and accepts its first order.")
	d.ping(asha, d.near)
	customer := d.near.north(3000)
	first := d.ready(customer)
	kitchen := first.Pickup
	d.ping(asha, kitchen.north(400))
	who, f := d.waitForOffer(&first, soon, asha)
	if who < 0 {
		d.stop("Asha was not offered the first order")
	}
	d.accept(asha, f)
	d.check(f.BatchedWith == "", "the first order goes with no other one")

	d.step("Ben arrives, 100 m from the restaurant: the nearest rider now, and free.")
	d.ping(ben, kitchen.north(100))
	far := d.ready(customer.north(5000))
	who, f = d.waitForOffer(&far, soon, riders...)
	if who < 0 {
		d.stop("nobody was offered the second order")
	}
	d.check(who == 1 && f.BatchedWith == "", "an order for a customer 5 km from the first one goes to %s, %d m away", names[who], f.DistanceM)
	d.accept(riders[who], f)

	second := d.ready(customer.north(300))
	who, f = d.waitForOffer(&second, soon, riders...)
	if who < 0 {
		d.stop("nobody was offered the third order")
	}
	d.check(who == 0 && f.BatchedWith == first.ID,
		"an order for a customer 300 m from the first one goes to %s, %d m away,\nalthough Ben has a free slot and is nearer", names[who], f.DistanceM)
	if f.BatchedWith != first.ID {
		d.stop("the offer is not batched. Is BATCHING off on this server?")
	}
	d.accept(riders[who], f)
	d.check(d.look(second).BatchedWith == first.ID, "GET /api/orders/%s says\nbatched_with: %s", second.ID, first.ID)

	d.step("The ETA knows that it is one trip: the restaurant, the first customer, the second.")
	etas := func(when string) {
		a, b := d.look(first).ETASeconds, d.look(second).ETASeconds
		if a == nil || b == nil {
			d.check(false, "%s there is no ETA", when)
			return
		}
		// 300 m further and the handoff to the first customer. A second visit to the
		// restaurant would be 6 km more.
		d.check(*b > *a && *b-*a < 300, "%-22s first %s, second %s", when, clock(*a), clock(*b))
	}
	etas("before the pickups:")
	d.ping(asha, kitchen)
	d.status(second, "PICKED_UP", asha)
	etas("between the pickups:")
	d.status(first, "PICKED_UP", asha)
	etas("after the pickups:")

	d.deliver(first, asha)
	d.deliver(second, asha)
	d.check(true, "Asha delivered both")
}

func clock(seconds int) string { return (time.Duration(seconds) * time.Second).String() }
