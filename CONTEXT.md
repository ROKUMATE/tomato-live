# CONTEXT

Living state. Rewrite it at the end of every step; don't append.

## Current state

Steps 1 (foundation), 2 (orders, payments, eval actors), 3 (rider locations, dispatch), 4 (two queue fixes, simulator), 5 (live tracking, ETA), 6 (support, delay reasons), 7 (deployment) and 8 (rate limits, batching, surge) are merged. Step 9 (all pages, their design in `web/DESIGN.md`, and the API for them) is merged too. Step 10, a review without new features, is merged. Step 11 is merged: a limit of streams for the whole process, a warning for riders who come by a link, support tried with a real key, and the documents for the judges (README, `docs/API.md`). Every mandatory requirement of the brief is there, and three bonus features, each with a flag that is on by default. Step 12 was deployment day: **the site is live** (below), and `main` runs there.

Working:
- Accounts, 24h JWTs and the guards in `internal/auth`. Error envelope, health checks, `/docs`, graceful shutdown.
- **Orders** (`internal/orders`): idempotent create, reads, lists, restaurants with menus. `orders.Transition` is the only code that changes a status.
- **Payments** (`internal/payments`): signed webhook, and a mock provider that calls it over HTTP.
- **Riders** (`internal/riders`): pings into Redis by a Lua script, nearest search, sweeper; list, accept and decline offers.
- **Dispatch** (`internal/dispatch`): the worker of ARCHITECTURE section 7. `steps.go` holds one function per transaction, `search.go` the choice of riders, `dispatch.go` the loop.
- **Live tracking** (`internal/track`, section 8): `hub.go` owns the one Redis subscription connection, `feed.go` is one followed order, `client.go` the queue of one stream, `view.go` what a follower sees, `handler.go` the SSE route. `track/eta` is the ETA, arithmetic only. `riders/live.go` is what the location store does for it.
- **Support** (`internal/support`, section 10): `delay.go` has the delay rules and `check.go` the checker, both pure. `facts.go` reads orders for both routes, `llm.go` is the model with its tools, `template.go` all words that we write ourselves, `limit.go` the limits, `ops.go` the delay report.
- **Rate limits** (`internal/ratelimit`, section 11): a bucket in Lua, `clientip.go` for the address behind Caddy, and the count of open streams. `limitOf` in `httpapi/router.go` puts routes into groups, and `TestEveryRouteHasItsLimit` fails for a route that nobody thought of.
- **Batching** (section 11): `preferPairs` in `dispatch/search.go`. The ETA of a pair is `track/route.go`, which orders a rider's stops anew for every ping.
- **Surge** (`internal/surge`, section 11): `surge.go` counts every 2s, `grid.go` is the map of cells. Dispatch asks it with `At`.
- **Demos** (`cmd/demo`, `scripts/demo-*.sh`): one per bonus feature, over HTTP only, with accounts of their own at a random place.
- **Eval actors** (`internal/evalhooks`), only with `EVAL_MODE=true`. Riders are placed within 1 km of `near`.
- **Race suite** in `test/race` (G1), two copies of the app on one database. `make race` runs it 20 times with the bonus features on, `make race FLAGS=off` without them. CI does both.
- **Simulator** in `cmd/sim` (G2), over HTTP only. `history.go` is its record, `check.go` the rules, both free of I/O. It names every 5xx with its request id. The linter forbids it, `cmd/demo` and `test/contract` to import `internal/`.
- **Stream tests** in `internal/httpapi/track_test.go` run through the real `httpapi.Serve` with its timeouts. The load test and the goroutine count are not parallel, on purpose. Hub tests with a movable clock are in `internal/track`.
- **Deployment** (`docker-compose.prod.yml`, `deploy/`, `scripts/`; ARCHITECTURE section 2). `deploy/on-server.sh` is the part that runs on the server, and every release brings its own copy. `scripts/verify-live.sh` checks a deployment from outside; its own checks are `test/contract/live_test.go` (build tag `live`). `test/deploy/run.sh` tries all of it against a container that stands in for the server.
- **API for the pages**: names, `stops_before` and step times on orders and events, `?status=`, `GET /api/ops/riders`, and the role `viewer` (ARCHITECTURE sections 8 and 12). `TestViewerMayOnlyRead` in `internal/httpapi/viewer_test.go` tries every route with a viewer's token.
- **Pages** (`web/`, `web/web.go`, `internal/httpapi/pages.go`). `src/api/stream.ts` follows an order with fetch, `src/tracking/view.ts` says what the page says, `src/map/engine.ts` moves pins and plates outside React, `src/map/place.ts` decides which plate goes where. `src/map/city.ts` is the ops map, with the riders on one canvas. `src/map/stops.ts` is the rider's.
- **The demo** (`web/src/demo`): `engine.ts` makes all calls and moves the riders, `stage.ts` says from the server's answers which stage it is and whose turn, `session.ts` keeps it in `sessionStorage`. "Play it for me" takes 110s.
- **Browser tests** (`web/e2e`): `states.ts` (tracking) and `pages.ts` (rider, restaurant, ops, demo) are the tables of all states with the canvas's data, used for the checks and for the pictures in `web/screenshots`. `tracking.spec.ts`, `home.spec.ts` and `demo.spec.ts` need a real server. Chromium in CI, Firefox and WebKit in `browsers.yml`.
- CI: the pages (types up to date, lint, unit tests, build, Playwright with stubbed tiles), lint, shellcheck, sqlc check, tests with `-race`, the race suite 3 times with the flags on and off (20 times and the big simulation: `heavy.yml`, by hand), build, `make dev`, a short simulation, `make contract`, the demos, and the production stack with `make contract` through Caddy.

## The live server

`https://64.227.169.220.sslip.io`, since 27 December 2026: DigitalOcean, Bangalore, Ubuntu 24.04, 2 vCPU, 4 GB, 77 GB of disk. It has to stay up until 31 January 2027. What only a real server could prove:

- **The certificate** came from Let's Encrypt at the first try and is valid until 27 March 2027. Caddy renews it.
- **The firewall**: 5432, 6379 and 8080 are closed from outside.
- **A reboot**: ready again after 18 s, with the same commit and all data. Swap is active.
- **Speed**: all 10 checks of `verify-live.sh` passed. The numbers are in the README. The app used 49 MB at most, Postgres 185 MB, Redis 8 MB, Caddy 60 MB, and swap stayed empty. Building a release next to the running one was not measured.
- **The language model**: 6 questions in English, Hindi and Hinglish, all answered by it, all with the right status. One Hinglish answer put the ETA into the wrong sentence: "In about 22 minutes Rider ke baare mein jaankari abhi tak confirm nahi hui hai".

## Decisions

- **The frontend's design is "By place"** (the user's choice out of three): a green map, one big number, facts where they happened. `web/DESIGN.md` has the rules and the link to the canvas.
- **Tomato red means "live, or needs attention now"** (the user's rule), and never alone. So riders on the ops map are never red, and a late order isn't either.
- **Maps are MapLibre with OpenFreeMap tiles**, recoloured (the user's choice). They come from outside, so every screen must work without them.
- **We draw no route ahead and no invented trail** (the user's rule). A trail is only what this page has received.
- **`EVAL_MODE` off also ends old viewer tokens** (401), not only the route.
- **A viewer sees an order only if everybody on it is from `/api/eval/actors`** (the user agreed). So an eval order that a registered rider takes disappears for them.
- **A leftover is an open order placed over 60 minutes ago** (the user's rule), and it is left out only on request: `?recent=true`. `/api/ops/delays` without it answers as before, because the orders that are latest would vanish from it. So those counts can still be mostly leftovers. With 3,000 leftovers each query takes under 4 ms, and no new index was needed.
- **The demo stops after 15 minutes without a press**, or a forgotten tab would send positions for ever.
- **The demo's clock is a small worker** (`lib/ticker.ts`), because browsers slow the timers of a hidden tab down to one a minute, and the riders would go offline while the visitor looks at a full-screen tab.
- **The yes to sharing a position belongs to one rider** (`usePosition.ts`), so the next one to sign in on the same tab is asked again. Found by the security review.
- **A rider who came by a link is warned first** (`#t=` without `by=demo`; the user's wish): whoever made the link has the account too, and gets the position. An earlier yes in the same tab doesn't count. `session.ts`, `RiderPage.test.tsx`.
- **At most 5,000 live streams in one process** (`MAX_STREAMS`, the user's number), counted in the tracking hub, so that it holds with `RATE_LIMIT=false` too. `TestAtMostMaxStreams`.
- **The model gets one second try** when the check refuses its text. With the real model about one answer in ten broke a rule by chance, also for plain questions. The checker is the same for both. `TestModelTriesOnceMore`.
- **The prompt shows how to decline without naming what was asked for.** The checker throws "I can't give refunds" away as well, so before that every demand for a refund ended in a template.
- **The README's numbers belong to one commit** (`a160774`), one run on the live server and three on GitHub. The live server had the same files under the id `a834320`: afterwards one line was removed from all commit messages, which gave every commit a new id. Whoever changes dispatch and quotes new ones changes all of them together.
- **The notes for presenting are not in the repo** (the user's choice), only on the user's laptop. The history still has them.
- **Firefox and WebKit have a workflow of their own**, `browsers.yml`, so that `heavy.yml` is red only when dispatch is.
- **A rider's page opened by the demo never asks for the browser's position.** It hears the demo's through a `BroadcastChannel`.
- **Each tab has its own demo**, because its accounts and tokens lie in `sessionStorage`. A reload goes on.
- **The map's file is asked for only after the text is painted.** With both at once, Lighthouse had the ETA at 3.8s on a slow phone, afterwards at 1.8s.
- **`web/dist` holds only `.gitkeep` in git.** `go build` and `go test` work without Node, and `web.Files()` is then nil.
- **`tsc` doesn't run in the Dockerfile**, only in CI: releases are built on the 4 GB server. The Node stage works with 512 MB.
- **The fonts are served by us** (Anek Latin and Anek Devanagari, OFL 1.1), so no page depends on Google.
- **Reads have a limit of their own**, 30,000 per minute (the user's choice). Polling offers every second and following orders must not use up the 3,000 for everything else.
- **The flags are on in the code too**, not only in `.env.example`, so an old `.env` on a server doesn't silently lack a feature.
- **`batched_with` has no foreign key**, on purpose: with one, offering the second order while the first is delivered is a deadlock. Seen in `TestBatchWhileTheFirstOrderEnds`.
- **Batching prefers within a rank only.** A rider of another test run, or one who refused the order, is not asked first because of it.
- **A batch stays one stop between its pickups** until the rider pings from over 200 m away. A position from before the pickup doesn't count, nor does a seeded one. `TestETAOfAPair`.
- **An open offer counts as demand and as supply** (the user's choice). So the offers of a surge don't change its ratio.
- **Offers store `surge` next to `surge_ratio`**, because the ratio can't tell: 2 orders and no rider are 2.0 and no surge.
- **`GET offers` also returns `surge` and `surge_ratio`.** The simulator, the demos and the contract tests see HTTP only.
- **The demos are in Go.** JSON in bash without `jq` is fragile, and `verify-live.sh` needs Go already.

- **`deploy.sh SERVER HOSTNAME` takes arguments, not variables.** Bash sets `$HOSTNAME` itself, so a forgotten one would deploy under the name of the laptop.
- **A bad certificate doesn't roll back.** The app is healthy then, and going back would not help. `deploy.sh` exits with 2.
- **`on-server.sh` finishes without SSH** (`tee -p` to `/opt/tomato/last-run.log`), or a lost connection would leave a broken release running. `lose_connection` in `test/deploy/run.sh`.
- **The stand-in server masks `systemd-binfmt`.** That service empties a list in the kernel that all containers share, and then no amd64 image runs on the laptop any more.
- **Going back doesn't migrate back.** So a migration must leave a schema that the release before can work with. `never-ready` in `test/deploy/run.sh`.
- **`reset-data.sh` keeps the certificates**, because Let's Encrypt gives only a few per week.
- **The key goes in with a new container, not a restart**, which would keep the old environment.
- **No automatic reboot** after security updates. It would cut every stream, maybe in front of the judges.
- **A client that hangs up is a 499 only if the error is a cancellation too.** Something that really broke at the same moment stays an error. The connection is cut, because net/http would answer with an empty 200. `TestHangUpIsNotAServerError`.
- **Support throws away every mention of what nobody does**, even "I can't give refunds" (`promise.go`). Two templates changed for it: one said that a payment "is due to be refunded", and nobody pays it back.
- **Unpaid orders are not in `/api/ops/delays`** (the user's choice). They have no promise, so its count of `PAYMENT_PENDING` is always 0. Support still gives that reason.
- **Templates are in English only** (the user's choice), also for a question in Hindi.
- **The placeholders are checked, not the filled text**, against facts that are read again after the model has answered. `TestStatusChangesWhileTheModelThinks`.
- **Every answer needs `{{status}}` or `{{delay_reason}}`**, whichever the question asks for. Who doesn't ask why gets the status, so "say that it is delivered" does too.
- **`LLM_DAILY_LIMIT` counts requests to the model, not questions.** One question takes two or three, and up to one more for the second try. The SDK's own retries are off, because the limit wouldn't see them. `TestToolRoundsAndRetriesAreLimited`.
- **`tool_calls` is what the model called**, so it is empty without a key. Our own reads are not passed off as tool calls.
- **The rules count from the promise.** So a payment that took long is no reason once the order is accepted, and the costs add up to the delay. `TestCostsAddUpToTheDelay`.
- **A rider without any position is offline, but only as far as Redis can know** (`RiderPosition.UnseenSince`). It counts from the assignment or from the start of Redis, whichever is later, because a restart forgets everybody until their next ping. When Redis doesn't answer, the rider is not called offline. `TestRiderWhoNeverSentAPosition`, `TestUnseenRider`.
- **Where the brief is open, both readings work** (ARCHITECTURE section 5): numbers as text (`platform/lenient`), a slash at the end (`trimSlash`), more names for a field. Found by somebody who tested us with only the brief. `Two_ways_to_write_it` in the contract tests.
- **`lenient` never returns an error.** The JSON decoder loses the field's name when an own type fails. So what isn't a number becomes one that no range allows (NaN, or the smallest int), and every field that uses it must check its range.
- **A webhook amount is in rupees only** (the user's choice). Paise are a 422, because 24000 could also be a wrong amount.
- **An event without a `type` is a 400**, while one of another type is a 200 that does nothing.
- **Running late without a cost** is `NO_RIDER_AVAILABLE`: the ETA of an order without a rider assumes one 2 km away, which the promise didn't plan for when the kitchen needs longer than that. It happens to many orders for the moment between ready and assigned.
- **`Hub.Live` is `LiveMany` for one order**, so that the delay report costs a fixed number of queries. `TestLiveManyIsLiveForEach`.
- **No `FINISHED_ONLY` any more**: nothing in the contract tests is pending.
- **One feed per followed order, not per stream (changed ARCHITECTURE section 8).** 500 clients on 100 orders cost 100 reads every 5s instead of 500, and each event is encoded once.
- **Skipped statuses are filled in** from the order's row (`orders.StepsSince`), because a payment, ACCEPTED and READY can commit within milliseconds. `TestEveryStepIsSent`.
- **A snapshot is never older than its client.** Who joins while the order is being read waits for the next read.
- **A ping is recognised by its time and its place.** The same one arrives twice, rounded differently by the channel and the hash. The time alone would drop the second of two pings in one millisecond. `TestTwoPingsInOneMillisecond`.
- **A failed Redis subscription is repeated after a second.** go-redis connects again inside the failing call, before it has noted the new channels, so it would never subscribe to them. `TestSubscriptionThatFailsIsRepeated`.
- **Each write to a stream has 10s, and 1s during a shutdown.** The server's timeouts are off for the route, so a client that stops reading would hold a goroutine for ever and hold up the shutdown. `TestClientWhoNeverReadsIsCut`.
- **A finished order shows its rider without a position**, or a customer could follow the rider to the next one's home.
- **An offer that is made is not published**, since customers can't see it. Declined and expired ones are.
- **Order of two orders on one rider:** what they carry first, then what they accepted first (`offers.responded_at`). So a new order never delays an earlier one. Riders may do it differently, and then the ETA corrects itself.
- **`eta` is in its own package**, because `orders` needs it for `promised_at` and `track` imports `orders`.
- **"No jump over 30%"** is tested on the plain change while the ETA is above 30s. Below that, 5 seconds going by are already more than 30%, so the change is measured against what the ETA before had predicted.
- **Simulator, followers:** a connection that the network cuts is opened again and only counted. A stream that the server ends early is a violation.
- **New orders go before waiting ones** (`dispatch_jobs.waiting`, section 7; the user's choice). With 2,500 waiting orders and 8 workers a new one is offered within about 0.02s. Before, it got no offer within 20s. `TestNewOrderIsNotStarved`.
- **Waiting orders take turns** (`LeaseJob`, section 7). Among them the one that has been due for longest goes first, and the longest-waiting one only within the same second. With `ready_at` alone, 600 leftovers of an earlier run at the same place kept 8 workers so busy that an order that had waited once was never tried again, although a rider of its own batch was free. `TestEveryWaitingOrderGetsItsTurn`.
- **Every call to `/api/eval/actors` is a batch** (`users.eval_batch`, section 6; the user's choice). It outranks refused and seeded, and riders of another batch count as a last resort for the 5 km circle too, so the search looks up to 8 km for a rider of the order's own batch first. `TestLeftoverRidersComeLast`, `TestLeftoverOrdersLeaveTheNextTestAlone`, `TestBatchesThatStillMatch`.
- **The two fixes share migration 00003.** Neither touches a lock or a guard.
- **Simulator, lost orders:** every order that is created and not delivered when `--wait` is over counts as lost, also one that still waits for a rider. From outside there is no telling a slow dispatch from one that dropped the order.
- **Simulator, no false alarms:** a rider holds an order from the answer to the accept until the request that ends it is sent. The server held it for longer on both sides.
- **Simulator, `--speed`** is in metres per second, 25 by default, about three times as fast as a scooter in town, so that a run takes minutes.
- **Simulator, `--seed`** repeats the choices, not the ids: event ids are global, so a second run with the same ones would never pay its orders.
- **`G2_simulator` in the contract tests** uses riders who answer every offer, to stay under a minute. The runs in CI and in `race-check` have riders who don't.
- **Webhook lock order (changed ARCHITECTURE section 9).** The order is locked before the payment event is inserted. The insert's foreign key takes KEY SHARE on the order, so with the old sequence two events for one order each held KEY SHARE and waited for the other's FOR UPDATE: a deadlock, and a 500. `TestTwoEventsPerOrderInParallelDoNotDeadlock` failed with 40P01 on the old sequence. The same trap waits for anything that inserts an offer, event or job before locking its order.
- **Order of checks on a status change:** not yours 403, then impossible move 409, then wrong role 403, then unpaid 409.
- **Request hash** covers the whole JSON body, even fields we ignore, but not spacing or key order. A replay is looked up before pricing, so a menu change can't break a retry.
- **Default menu price** is that of the menu's first dish. An item given by name takes the client's price in EVAL_MODE, and the menu's otherwise.
- **An address sent as text** in `delivery_address` or `address` is ignored and the stored address is used. In the other fields it is a 400, or ignored in EVAL_MODE (the user's choice).
- **A numeric `id` in an order item** stands for its digits. Clients may send ids of their own there, which used to be ignored.
- **Menus** come from an optional `menu` at registration (the user's choice). The server numbers the dishes `m1`, `m2`…
- **Cancelling and accepting leave the dispatch job** for the worker to delete, as section 7 step A says.
- **Waiting orders retry on the next whole second (changed ARCHITECTURE section 7, step B.5; the user's choice).** With "+1s" each one kept its own phase, so `ORDER BY ready_at` had nothing to compare and a newer order could take the slot an older one was waiting for. `TestLongestWaitingOrderGoesFirst`.
- **The search goes on past 50 riders while it sees only seeded ones** (section 6). `TestCandidatesBehindACrowd`.
- **Seeded beats refused:** a rider who declined or missed this order ranks after a seeded rider who has not had it. Section 7 says to skip them while anyone else is available.
- **`no_rider_available` once per waiting spell** is decided by a query, from the last offer's time. No extra column.
- **`rider:{id}` has no hash until the first real ping.** Seeded riders can accept without ever pinging. Their position then comes from `geo:riders`, marked `stale`.
- **Pings need the role rider or admin**, not only the right id, or a customer could appear on the map under their own id.
- **Postgres ends transactions idle for 10s** (`pg.Connect`), so a host that vanishes can't hold an order's lock.
- **Every Redis call has a time limit** (`ContextTimeoutEnabled` in `platform/redis`). Without it, a Redis that hangs held `/api/eval/actors` for over 40s.
- **Mock payments** use event id `evt_mock_<order id>`, so paying twice is a replay. The route exists only with `MOCK_PAYMENTS=true` (off in code, on in `.env.example`), because it lets customers pay without money. The judges' deployment needs it on. Found by the security review.
- **Lists** use `limit` and an opaque `cursor`, and need a token.
- **Register:** restaurants must send `location`. Admins come only from `ADMIN_EMAIL` and `ADMIN_PASSWORD`.
- **`RequireRole` does not imply admin**; `RequireOwner` and `RequireSelf` let admins through.
- **Heavy checks run on GitHub, not on the laptop**, which overheats (CLAUDE.md "Laptop"). A push of only `.md` files or `web/screenshots` runs no CI.
- **Run `make race` with nothing else running.** Next to the contract tests, `TestWorkerDiesAfterLeasing` once missed its 1.7s (1 of 20). Alone it passes 20 of 20. With 14 busy loops, `main` and step 9 had the same median times, and one miss in 80 runs of each test on step 9, none on `main`.
- **The main race must also pass on a small CI runner.** It failed there with the invariants intact: with `-race` on 2 slow CPUs, pings took over 1s (503) and dispatch ticks over 5s (the lease). So `make test` runs `test/race` last and by itself, riders in that test poll every 100–200ms and ping every 5s, and its lease is 30s. A 5xx or a logged error still fails it. To reproduce a slow runner, pin Postgres, Redis and the test binary to one CPU with `docker run --cpuset-cpus`.
- **A job goes as soon as its order is found finished**, also in the offer and retry steps, not only in settle. Before, an order cancelled in the middle of a tick left its job until the lease ended. `TestOrderFinishedDuringATick`.
- **Pools:** `DB_MAX_CONNS` is 30; compose Postgres allows 200 connections. Tests need a server that allows about 300 (the containers allow 500).
- **Packages beyond the section 3 layout:** `httpapi/respond`, `httpapi/page`, `menu`, `platform/{money,geo,lenient,logging,reqid,pg/dbgen}`, `testkit`.

## Known gaps

- **READY orders are never dropped.** Leftovers of old test runs are tried again and again for ever, after 10 minutes only every 10 seconds (section 7). New orders don't notice them, but every waiting order shares the workers with them. Measured on GitHub's machines with 8 workers and 2,500 leftovers at the same place: a waiting order gets a rider who becomes free after 1.0 to 1.8s (median), and 7.6 to 8.2s before this change. Leftovers under 10 minutes still cost as much as before. `make measure`, and CI runs it.
- **An order that has waited for over 10 minutes can miss a rider** who is free only between two of its tries, and a younger waiting order gets them.
- **A leftover rider can still cost an order 30s.** When all riders of its own batch are full, an order in its first minute as READY may be offered to a rider of an earlier run who was seen within the last minute. Nobody answers. It follows from the 60s rule, and ends a minute after the earlier run. The other way round, a leftover order can take a rider of the new run during its own first minute.
- **Batches can't help when riders and restaurants come from separate calls.** Such an order has no riders of its own, so everybody nearby will do, leftovers included.
- **In a lasting shortage new orders win.** They are tried at once and go first, so an old order can wait until the stream of new ones thins out.
- **Many workers at one hotspot lose many races.** They all pick the nearest free rider, one transaction each, and queue on that rider's row. On one slow CPU with `-race`, slow ticks tried 8 full riders on average and 23 at most, and took up to 5s. It is safe, and an order whose tick runs out of time is tried again when its lease ends. Reloading the free riders after 1 lost race instead of 10 was tried and did not help.
- **A rider who never pings disappears from `GET` after 60s**, when the sweeper takes them out of `geo:riders`. The ETA is then that of a rider whose position nobody knows. A stream that is already open keeps the last position.
- **The ETA of an order notices the rider's other order up to 5s late**, with the next read, because nobody publishes to it.
- **While Redis hangs, a status change can take 1s longer**: publishing waits that long before it gives up.
- **The checker guards statuses, numbers, times, promises, and "on time" about a late order.** Another false claim, such as "it's raining", is forbidden only by the prompt. It works with lists of words, so an unusual wording can slip through. Statuses are recognised in English, Hindi and Hinglish. Other scripts are thrown away, but not other languages in Latin letters.
- **The filled-in words are English in Hinglish**: "Aapka order: accepted and being prepared." Answers in Devanagari get Hindi ones. Now and then the model mixes the two scripts, or adds harmless filler ("please check the Tomato app"): seen in the trial with a real key.
- **Anybody can use up the daily limit** of the model. Then everybody gets templates until midnight UTC.
- **The delay report looks at every candidate of 24 hours for every page**, 5,000 at most.
- **Two orders whose offers are open at the same moment are not marked as a pair**, even if one rider gets both. Only an accepted order makes one. So of a burst, the first orders go out alone.
- **The limits of 1,000 streams per account and 5,000 in total count in one process.** With two copies of the app it is that much in each. Nobody has opened 5,000 at once: the test uses a small limit. An open stream doesn't end when its token expires.
- **Without Caddy, all clients behind Docker's IPv6 proxy may share one address**, and so the limits for login and eval actors. The production stack doesn't have this.
- **A leftover order counts as demand for its first 10 minutes.** Five of them at one place without riders are a surge there. That only makes the search go further.
- **Surge measures the restaurants' surroundings within about 1.5 km**, while the search goes up to 5 km. So it can see a surge where riders 3 km away are free. They are still asked first, because the wider circle comes last.
- The race test that restarts Redis needs Docker. It is skipped when `TEST_REDIS_URL` is set.
- Orders accepted before step 5 have no `promised_at`.
- **`REFUND_DUE` is only a mark.** Nobody pays the money back, and support doesn't say that anybody will.
- **A deployment takes the site away for about a second** (measured on the stand-in), because Caddy is replaced too. While only the app is replaced, requests wait up to 5s. Open streams are cut and browsers connect again.
- **There are no backups** of the server's database.
- **The demo runs in the visitor's tab.** Closed too early, its order stays where it was and becomes a leftover. It also needs `MOCK_PAYMENTS`.
- **The rider, board and ops pages poll** (every 1s, every 5s, and every 2 to 10s); only tracking and the demo's customer have a stream.
- **Nobody has attacked the API on purpose yet.** Step 10 planned it, and the safety filter of the model stopped the subagent before it reported anything. The rules it was to try have tests of their own (`TestOrdersOfOthersAre403`, `TestWebhookRejects`, `TestViewerMayOnlyRead`, `TestNoTokenInTheLogs`, `support/check_test.go`, `limits_test.go`), but those were written by whoever wrote the code. The git history was searched for secrets, and there are none.
- **A client that knows the brief alone still gets a 400 or 422** for: an amount in paise or none, a float sum like 299.96999999999997, a timestamp in milliseconds, no `Idempotency-Key`, `/api/eval/actors` without `near`, and a registration without a name or role. Each could hide a real mistake.
- **Not tried:** a real phone, a screen reader, and the maps in Firefox. In `browsers.yml` WebKit passes everything, and Firefox 94 of 103: GitHub's machine gives it no WebGL ("AllowWebgl2:false"), so the 8 tests that need a map fail and the pages show their list instead. The ninth (`rider no-position`) waits for the browser to refuse a position, and headless Firefox leaves the question open. Playwright's Firefox doesn't start on macOS 27.3.
- **On some of GitHub's machines their own `outbound-proxy` holds 127.0.0.2:443** (3 of 12 looked at; actions/runner-images#15496). `scripts/ci-ports.sh` then publishes Caddy on 127.0.0.1 only. Anybody else on ports 80 or 443 fails the job `production`, with their name.
- **A tracking page that is opened late has no trail**, on purpose.
- **Two traces of registered people reach a viewer**, neither with a name: `batched_with` can hold the id of an order the viewer can't see, and a test rider's `load` counts every order they carry.
- Menus can't be changed after registration.
- Tokens can't be revoked.

## Do the bonus features help?

**Not in the simulator.** One pair of runs side by side, each on a fresh stack: `--riders 60 --orders 300 --clusters --seed 42`, flags on and off. No violations and no 5xx in either.

| From READY to | on, p50 | off, p50 | on, p95 | off, p95 |
|---|---|---|---|---|
| accept | 30.8s | 8.2s | 136.1s | 124.8s |
| delivered | 156.5s | 142.1s | 316.7s | 306.6s |

With the flags on, 42 orders were batched and 214 of 364 offers were made in a surge. One pair can't tell a small loss from chance: the seed repeats the orders and the riders, but the server places the restaurants at random. Why no gain is no surprise:
- All 60 riders start within 1 km, so a wider radius finds nobody new. Surge is for riders who are far away, as in `scripts/demo-surge.sh`.
- With 120 slots for 300 orders, nearly every order waits for a slot, and batching makes none.
- Simulated riders ride to the nearest stop, whatever the server planned.

Three pairs were planned. The first try ran six stacks at once, overloaded Docker and was thrown away. The second was stopped after one pair, because the laptop got hot. For better numbers, run more pairs on a server, one at a time.

## What's next

1. **Until 31 January**: keep the server, its address and the key of the model alive. The name contains the address, so a new server would need a new link.
2. **The case "nothing" in `TestEveryStepIsSent`** never looks at the stream, so it can't fail.
3. **An attack by somebody who didn't write the code**, see "Known gaps". For the user to decide how.
