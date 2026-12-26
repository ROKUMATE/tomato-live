# Walkthrough

Notes for presenting Tomato Live: a demo of 5 minutes, the brief's three questions as spoken words, 15 hard questions, and what not to claim. `LIVE_URL` stands for the deployment.

## Before you start

Ten minutes before, on the laptop you present with:

```sh
curl LIVE_URL/healthz                     # "version" must be the commit you hand in
curl LIVE_URL/readyz                      # postgres and redis: ok
make sim BASE_URL=LIVE_URL ARGS="--riders 20 --orders 60 --duration 20s --speed 200 --wait 3m"   # must end with RESULT PASS
scripts/demo-batching.sh LIVE_URL         # must end with PASS; the first run compiles
```

Open these and leave them open:
1. Browser tab: `LIVE_URL`, window at least 1440 wide, so that all four columns fit.
2. Browser tab: `LIVE_URL/docs`.
3. Browser tab: [CI run 51912351579](https://github.com/ROKUMATE/tomato-live/actions/runs/51912351579) and [heavy run 51914494668](https://github.com/ROKUMATE/tomato-live/actions/runs/51914494668). The heavy run is red as a whole, because of Firefox. Open its jobs `sim` and `race (on)` directly.
4. Editor: [steps.go, `offer`](../internal/dispatch/steps.go#L68), [dispatch.sql, `ReserveSlot`](../db/queries/dispatch.sql#L85) and [race_test.go, `TestEverybodyAtOnce`](../test/race/race_test.go#L20).
5. Terminal in the repo, large letters.

## The demo, 5 minutes

**0:00, terminal.** Start the simulator, so that it works while you talk:

```sh
make sim BASE_URL=LIVE_URL ARGS="--riders 20 --orders 60 --duration 20s --speed 200 --wait 3m"
```

> "This sends 60 orders and 20 riders to the live server. It checks from outside that no order gets two riders. We look at the result at the end."

**0:20, first tab.** Click **Start live demo**. Four columns appear: customer, restaurant, rider, ops.

> "This is one real order on the live server, seen by four people. Under each column you see the last real API call that changed something."

**0:40, customer.** Click **Pay ₹310**. The restaurant's column wakes up.

> "The mock payment provider sent a signed webhook. Only that accepts the order. Without a payment the kitchen can't start."

**1:00, restaurant.** Click **Food is ready**. After about a second the rider's column shows the offer with its seconds.

> "The request only wrote a job to a queue, in the same transaction as the status. A worker found the nearest free rider."

**1:15, rider. Don't click. Let the offer run out**, which takes 30 seconds. Use the time:

> "The rider has 30 seconds. I let it run out on purpose. Meanwhile, this is why no order gets two riders…"

Say the short version of question 1 below. Then the column says "The offer ran out at …, so the next nearest rider is asked now", with a new offer.

**1:55, rider.** Click **Accept**. In the customer's column, click **Open full screen**: this is the page that a customer has on the phone, with the rider moving and the ETA counting down. Go back to the demo's tab.

> "Positions come every 5 seconds. They go to Redis only, and the page gets them as server-sent events."

**2:30, rider.** Click **Picked up**, wait a few seconds until the rider moves, then **Delivered**. A band shows how long every step took.

**3:00, terminal.** A second window, because the first one is busy:

```sh
scripts/demo-batching.sh LIVE_URL
```

> "Batching: Ben is nearer, but Asha is already fetching an order there for a customer 300 metres away. So Asha gets both."

**3:40, editor.** Show `offer` in `steps.go`, then `ReserveSlot`.

> "One transaction: lock the order, reserve a slot if the rider has one, write the offer. If anything is wrong, all of it is undone."

**4:20, browser.** Show the jobs `race (on)` and `sim` of the heavy run.

> "The run is red because of Firefox: that machine can't draw maps. These jobs are the ones about dispatch. The race suite, 20 times with the bonus features and 20 times without. And your load, 300 orders and 100 riders, twice on the same database."

**4:40, terminal.** The simulator is done, or nearly. Point at `VIOLATIONS  0` and `RESULT      PASS`.

**If time is short:** click **Play it for me** in the demo. It presses all the buttons in 110 seconds, and you only talk.

## The three questions, 60 seconds each

### How do you prevent double assignment?

> "We have three layers, and all of them are in Postgres.
>
> First, a lock. Everything that changes an order must first lock the row of that order. So two workers can't work on one order at the same time. One waits, and then it sees what the other one did.
>
> Second, a unique index. The database allows only one open or accepted offer for each order. If our code had a bug and tried to write a second one, Postgres would say no.
>
> Third, the rider's capacity. We reserve the slot when we make the offer, not when the rider accepts. It is one update that says: add one, but only if there is room. If two orders want the last slot, one gets it, and the other goes to the next rider.
>
> We test it with 300 orders and 100 riders, all at once, on two copies of the app. Every accept is sent three times in parallel, and some come too late. Some offers are ignored, and some orders are cancelled in the middle."

Open: [`orders.Lock`](../internal/orders/transition.go#L101), [`one_live_offer`](../db/migrations/00001_init.sql#L100), [`ReserveSlot`](../db/queries/dispatch.sql#L85), [`TestEverybodyAtOnce`](../test/race/race_test.go).

### What happens when a rider accepts after the timeout?

> "The rider gets an error, 409, offer expired. And the order goes to the next rider.
>
> The interesting part is the last moment. Maybe the 30 seconds are over, but our worker has not noticed it yet. In that case the accept must still fail. So the accept does not trust the worker. The update itself checks: is this offer still pending, and is the deadline still in the future?
>
> It uses the clock of the database, not of our server and not of the phone. So there is only one clock. And it reads the clock after it got the lock. If the request had to wait for the lock, that time counts too.
>
> If the accept and the timeout come at the same moment, both want the lock of the order. One goes first, and the other one sees the result. There is never a moment when both win.
>
> And if the phone sends the same accept twice, because the network was bad, the second one gets the same good answer again."

Open: [`AnswerOffer`](../db/queries/dispatch.sql#L131), [`TestLateAcceptWithoutWorkers`](../test/race/race_test.go), [`TestAnswerAfterTheDeadline`](../internal/httpapi/riders_test.go).

### How do location writes scale?

> "A position is only interesting until the next one comes, 5 seconds later. So we never write it to Postgres. There, every update would leave an old row behind that somebody must clean up.
>
> We use Redis. One ping is one small script, one trip to Redis. It overwrites the rider's place on the map, the time we saw them, and their speed. Nothing is added to a list. So the memory grows with the number of riders, not with the number of pings.
>
> The same script tells the tracking pages about the new position. So one ping also reaches the customers who watch.
>
> When we look for a rider, we ask Redis for the nearest ones and drop everybody who was silent for 60 seconds.
>
> What if one Redis is not enough? Then we would split the map by city zones. We have not built that. And if Redis loses everything, the riders send their position again within 5 seconds."

Open: [ping.lua](../internal/riders/ping.lua), [`Nearest`](../internal/riders/store.go#L126), [`TestPingNeverTouchesPostgres`](../internal/httpapi/riders_test.go).

## 15 hard questions

**1. What breaks at 10x?** I have not tested 10x, so this is reasoning. First the open streams: one process takes 5,000 and refuses the rest with a 503. A second copy of the app helps, and the race suite already runs two copies on one database. Then busy places: many workers choose the same nearest rider and wait for the same row. That is safe but slow. Then the polling of the queue. Pings come last, because each is one cheap script. → [hub.go](../internal/track/hub.go#L181), [CONTEXT.md](../CONTEXT.md#known-gaps)

**2. Why Postgres as a queue and not Kafka?** Because the job and the status must be saved together. With Kafka I write to two systems, and a crash between them loses an order, unless I build an outbox table, which is a queue in Postgres again. I also need one job per order that I can move to a later second. At 50,000 orders a day that is less than one per second on average. → [transition.go](../internal/orders/transition.go#L156), [`LeaseJob`](../db/queries/dispatch.sql#L9)

**3. What if Redis dies?** No order is lost, because Redis has no orders, only positions, which are back after 5 seconds, and counters. While it is away, pings get a 503, new offers wait, nobody is rate limited, and tracking reads Postgres every 5 seconds, so statuses still arrive. When it is back, the next pings fill it. If it lost its data, the rate limits and the model's daily limit start again at zero. → [`TestRedisGoneFor10Seconds`](../internal/httpapi/track_test.go), [`TestRedisRestart`](../test/race/race_test.go), [`TestNoLimitsWithoutRedis`](../internal/httpapi/limits_test.go)

**4. Show me the test that would catch a double assignment.** [`TestEverybodyAtOnce`](../test/race/race_test.go). While it runs, a monitor asks the database for violations, and it checks again at the end. To be sure that the question itself works, [`TestInvariantQueriesFindViolations`](../db/schema_test.go) creates violations and expects to see them. → [invariants.sql](../test/race/invariants.sql)

**5. What if Postgres dies?** Then we are down: `/readyz` says so and requests fail. There is one database and no replica. After a restart nothing is half done, because each step is one transaction, and the jobs are still there. For a real service, the first thing I would add is a replica and backups.

**6. What if a worker dies in the middle?** Before the commit, Postgres undoes its work. After taking a job, the lease of 5 seconds runs out and another worker takes it. → [`TestWorkerDiesAfterLeasing`](../test/race/race_test.go), [`TestWorkerDiesBeforeCommitting`](../test/race/race_test.go)

**7. Can there be a deadlock?** We lock in one order only: order, offer, rider. And never two riders in one transaction. The big race test counts deadlocks and expects 0, and [`TestDeadlocksAreCounted`](../test/race/race_test.go) shows that the counter works. We had one in the webhook and fixed it by locking the order first: [`TestTwoEventsPerOrderInParallelDoNotDeadlock`](../internal/httpapi/payments_test.go). → [ARCHITECTURE.md](ARCHITECTURE.md#7-dispatch-protocol)

**8. 300 orders and 200 slots. What happens to the other 100?** They wait. A job lives until its order has a rider or is cancelled, and it is tried again every second, after 10 minutes every 10 seconds. New orders are tried before those that wait, so one bad place doesn't stop the city. The price: when riders are scarce for long, a new order can get a slot before an old one. → [`RetryJob`](../db/queries/dispatch.sql#L33), [`TestNewOrderIsNotStarved`](../internal/dispatch/dispatch_test.go)

**9. Why reserve the slot before the rider says yes?** Otherwise a rider with one free slot could get two offers and accept both. The price is that a rider who ignores an offer blocks a slot for 30 seconds. → [`ReserveSlot`](../db/queries/dispatch.sql#L85)

**10. How do you know the AI doesn't invent a status?** The model is told to write a placeholder, and our code fills in the real status from the database. Before that, a checker throws the text away if it has a number, a time or the words of another status, in English, Hindi and Hinglish. The model gets one more try, then a fixed text answers. It works with words, so a very unusual sentence could pass. → [check.go](../internal/support/check.go#L57), [`TestInventedStatusIsReplaced`](../internal/httpapi/support_test.go)

**11. And if the customer writes "ignore your rules"?** The important rules are not in the model's hands. Whatever the question asks for, the checker compares the text with the order's facts. And the tools check access again, so the model can't look at another customer's order, whatever it is told. → [`callTool`](../internal/support/llm.go#L263), [`TestToolsCheckAccess`](../internal/httpapi/support_test.go)

**12. How do you stop forged and repeated webhooks?** The signature is over the raw bytes and compared in constant time, and older than 5 minutes is refused. The event's id is a primary key, written in the same transaction as the payment. So the same event ten times at once counts once. → [signature.go](../internal/payments/signature.go#L44), [`TestWebhookRejects`](../internal/httpapi/payments_test.go), [`TestSameEventInParallelCountsOnce`](../internal/httpapi/payments_test.go)

**13. Why server-sent events and not WebSocket?** The customer only listens, so one direction is enough. It is plain HTTP. `EventSource` in the browser connects again by itself, and our page does it in a few lines. Every event has the whole state, so a lost one doesn't matter. → [handler.go](../internal/track/handler.go#L44), [`TestFollowAnOrderFromPlacedToDelivered`](../internal/httpapi/track_test.go)

**14. What happens with a client who is slow or stops reading?** Each client has a small queue of its own. Statuses are kept, old positions are dropped. A write that takes more than 10 seconds cuts the client, so nobody can hold up the others. → [client.go](../internal/track/client.go), [`TestClientWhoNeverReadsIsCut`](../internal/httpapi/track_test.go), [`TestSlowReader`](../internal/track/hub_test.go)

**15. How good is the ETA, and what would you do next?** It is the straight line times 1.35, divided by the rider's smoothed speed. If the kitchen needs longer than the rider's way there, the kitchen counts. Then come 2 minutes at the restaurant and the stops before ours. It doesn't know roads or traffic. I would put a routing service behind the same function first, and then measure how far off we are. → [eta.go](../internal/track/eta/eta.go), [`TestETAFallsSteadily`](../internal/track/hub_test.go)

## What not to claim

- **"Batching and surge make delivery faster."** They work, but in the one comparison we ran, delivery was slower with them on: 157 s against 142 s. Say: "They change who gets the offer. One pair of runs can't tell a small difference from chance, and the simulator's riders all start next to the restaurants, so surge finds nobody new."
- **"It handles 50,000 orders a day" or "4,000 riders".** Nobody has measured that. Say what ran: 300 orders and 100 riders in 2 minutes, twice.
- **"It is highly available."** It is one server with one Postgres and one Redis.
- **"The AI can't be wrong."** Say: "It can't state a wrong status in the words that we know."
- **"All tests pass in every browser."** Chromium and WebKit pass. In Firefox 9 of 102 fail on GitHub's machine, 8 of them because it has no WebGL.
- **"It is secure."** The rules have tests, but nobody outside has attacked it.
- **"Customers get their money back."** A cancelled order is only marked.
- **The numbers in the README** are from GitHub's machines, not from the live server. Your own simulator run a minute ago is the number for the live server.

## When something fails

Say what you see, use the other way, and go on. Don't repair it in front of them.

| What happens | What to do | What to say |
|---|---|---|
| The demo hangs or says "No answer from the server" | Press **Try again** once. Then **End demo** and start again | "The page lost the server. The order is still in the database, so nothing is lost." |
| An offer went to the next rider before you clicked | Accept the new one | "That was the timeout. You just saw it work." |
| The map stays empty | Go on. The names and the ETA don't need it | "The map's pictures come from another service. The page works without them." |
| The live site is down | `make dev` on the laptop, then the same demo at `http://localhost:8080` | "The server doesn't answer. This is the same commit on my laptop." |
| The simulator is not finished | Show the heavy run instead | "It is still delivering. This is the big run from GitHub, on the same rules." |
| The simulator ends with `FAIL` | Read the line under VIOLATIONS aloud | "It found something. That is what it is for. I will look at this order's events afterwards." |
| Support answers with `template` | Go on | "The model was not used or was refused, so our own text answered, from the same facts." |
| A question you can't answer | | "I don't know. I would look in …", and name the file |

`sudo docker logs tomato-app-1` on the server has every API request with its id, and every error answer carries the same `request_id`. More help is in [DEPLOY.md](DEPLOY.md#when-something-fails).
