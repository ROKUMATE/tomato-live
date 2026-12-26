# Tomato Live: design

The design of the frontend. Every page is built. What came out differently is in [What differs from the canvas](#what-differs-from-the-canvas). Pictures of every state: `web/screenshots`.

Canvas: https://claude.ai/artifact/6bsVCjBdrxZcE2ELAPiPxB (private to its owner until they share it). Page "By place" has 52 artboards, page "Earlier directions" the three first ones.

Restaurants, riders and dishes on the canvas are invented. The roads are real, from OpenStreetMap.

## The idea

**By place.** The page is a green map, and every fact sits where it happened: the rider's name at the rider, the restaurant at its street. One big number answers the question that the person has. Everything is flat and square. Only buttons are round, so what is round can be pressed.

Five rules decide most questions:

1. **Tomato red means "live, or needs attention now", and nothing else.** It never carries a meaning alone: there is always a word or a shape too.
2. **We draw only what we know.** No route ahead, no invented trail, no guessed name.
3. **The big number never moves.** Its ground is flat green: no road and no label runs under it.
4. **The page works without the map.** Every fact on the map is also in the text below it.
5. **Late is said in words, not in red.** A late order is not an emergency for the customer.

## Colours

| Token | Value | Use |
|---|---|---|
| `land` | `#cfe0b4` | the ground of every page and of the map |
| `ink` | `#14301f` | text, lines, ordinary buttons, plates of people |
| `ink-soft` | `#2f4d37` | second text, names on the map |
| `white` | `#ffffff` | big roads, plates of places, the answer from support |
| `tomato` | `#d92d14` | live, or needs attention now. Only as a fill |
| `tomato-dark` | `#7c1809` | the used-up part of the countdown bar |
| `park` | `#bdd49c` | parks, and the blocks of a page that is loading |
| `road-small` | `#e2edcf` | small roads |
| `water` | `#a3cbd6` | water |
| `off` | `#9fb48b` | a button that can't be pressed now |
| `ink-hover` | `#2c5a3d` | hovered and pressed buttons and links |
| `hairline` | `#8fa67c` | lines between table rows, decoration only |

Contrast, calculated with the WCAG formula. Text needs 4.5, shapes that mean something need 3.

| Text on ground | Ratio | |
|---|---|---|
| ink on land | 10.2 | |
| ink on white, and white on ink | 14.3 | |
| ink-soft on land | 6.7 | |
| ink-soft on white | 9.4 | |
| ink-soft on park | 5.8 | names on the map |
| ink-soft on water | 5.4 | names on the map |
| ink on off | 6.4 | buttons that are off stay readable |
| white on tomato | 4.8 | |
| white on ink-hover | 8.0 | |
| ink-hover on land | 5.7 | hovered links |
| **tomato on land** | **3.5** | **never text.** Enough for a filled shape |
| **ink on tomato** | **2.9** | **never** |
| hairline on land | 1.9 | decoration only |

Where red may appear:

| Screen | Red | Never red |
|---|---|---|
| Tracking | the rider's live position; the mark of "No connection" | late, cancelled, a lost signal |
| Home | the button "Start live demo" | |
| Demo | "Your turn", the open offer, the rider's live position, an order that waits, a server that doesn't answer | |
| Rider | an open offer; the rider's own live position | Accept, which is ink: it must stand out from the red |
| Board | the one order that has waited longest for a rider, after 1 minute; "Not up to date" | food that takes longer than planned |
| Ops | orders that have waited over 1 minute for a rider; "Rider positions are not available" | riders, late orders, surge |

A position that is no longer live turns white with a dashed ink ring. So red always means that the server has heard from the rider within 20 seconds.

## Type

**Anek Latin** and **Anek Devanagari**, by Ek Type (India), one family drawn for both scripts. Licence: SIL Open Font License 1.1, which allows serving them from our own site; ship the licence text next to the files.

Checked in the font files:

- Both have ₹ (U+20B9) and `· — × – ’`. Neither has `→`, so draw arrows as shapes.
- Anek Devanagari has all 128 characters of U+0900–097F, plus Latin letters and digits. Support answers in Hindi too, and mixes both scripts in one sentence.
- Anek Latin has no Devanagari at all.

**We serve them ourselves.** No request goes to Google, so no judge's network can take the type away. Two variable woff2 files, width 100, weight 400–800, cut down with `pyftsubset`: Latin 48 KB, Devanagari 231 KB. Give the second one `unicode-range: U+0900-097F, U+200C-200D, U+25CC`, so that a browser only loads it for Hindi text. `font-display: swap`. The canvas itself still loads both from Google Fonts.

`font-family: "Anek Latin", "Anek Devanagari", system-ui, sans-serif`

| Size / line | Weight | Use |
|---|---|---|
| 248 / 180 | 700 | minutes to the door, at 390 px |
| 300 / 220 | 700 | the same at 1440 px |
| 200 / 150 | 700 | seconds left of an offer |
| 160 / 118 | 700 | the number of a column in the demo |
| 128 | 700 | minutes of the order that has waited longest, on the board |
| 116 and 63 | 700 | headline of the home page, 1440 and 390 px |
| 76, 60, 52, 48 | 700 | a word in place of the number: "Delivered", "You are offline" |
| 44 | 700 | "min" next to the number |
| 24–30 | 700 | the line under the number, section titles, order codes |
| 17–21 | 500, 700 | names, buttons, lists |
| 16 | 500, 700 | body |
| 14–15 | 500 | second lines, captions |
| 12 | 500 | only the map's attribution |

- Big numbers: letter-spacing −0.04em, words −0.02em, everything else 0.
- More than 99 minutes: 170 px, so that three digits fit 390 px. We don't switch to hours.
- Digits in tables and in columns of prices are tabular (`font-variant-numeric: tabular-nums`). Big numbers are not, because Anek draws its tabular digits differently (a 1 with a foot). A countdown gets a box of fixed width instead (214 px at size 200), so "seconds" stays in place.
- Text set by the user's browser may grow to 200 %: heights are minimums, except for the map.

## Spacing and shape

- Steps: 4, 8, 12, 16, 24, 32, 48. Page edge 16 px on phones, 24 on the board and the demo, 48 on the tracking page at 1440, 72 on the home page.
- Everything is square, except buttons: radius is half the height; 28 px for the huge ones of the rider.
- No shadows, no see-through layers, no gradients, except where the map fades into the ground.
- Lines are 2 px ink between sections and 1 px `hairline` between rows.
- Pressable things are at least 44 px high. The usual button is 48, on the home page 84 (72 on phones), for the rider 148 (Accept), 120, 112 and 96.
- The rider's button is at the bottom, full width, in reach of a thumb. Decline is small and at the top, far away from Accept.

## Motion

| What | How |
|---|---|
| Rider moves to a new position | one linear glide over 5 s, the time between two pings. A new ping starts from wherever the disc is |
| Camera makes room | 600 ms, ease-out |
| Support's answer opens | no movement; it is simply there |
| Countdown bar | one step per second, with the number |
| Hover, press | colour only, 100 ms |

Nothing pulses, blinks, bounces or shimmers. On this page, movement means that a rider moves.

**`prefers-reduced-motion: reduce`:** no glide and no camera flight. The disc and the camera jump to the new place. The countdown still counts, since it is information.

A glide longer than 1 km (a rider who was silent for a while) is a jump for everyone.

## Focus

`:focus-visible`: outline 3 px, offset 3 px, ink on green and white, white on red and ink. Order follows the page from top to bottom; on the map only the attribution takes focus, because pins and plates can't be pressed. The map itself is one labelled region, and says what the text below also says.

New statuses go to an `aria-live="polite"` line ("Picked up at 8:33 pm"). The ETA is announced when it changes by 2 minutes or more, not at each ping. A new offer is `role="alert"`; its countdown is `role="timer"` and is not read out each second.

## The map

**MapLibre GL JS** (6.23.1 was used for the canvas, BSD-3-Clause) with vector tiles from **OpenFreeMap**, `https://tiles.openfreemap.org/planet`, in the OpenMapTiles schema. No key. The attribution must be readable at all times: "OpenFreeMap © OpenMapTiles, data from OpenStreetMap".

### Layers, bottom to top

| Layer | From (class) | Colour | Min zoom | Width |
|---|---|---|---|---|
| `land` | background | `#cfe0b4` | 0 | |
| `park` | `park` | `#bdd49c` | 10 | |
| `green` | `landcover` (wood, grass) | `#bdd49c` | 10 | |
| `water` | `water` | `#a3cbd6` | 0 | |
| `road-small` | `transportation` (secondary, tertiary) | `#e2edcf` | 11 | 1.5 at 11, 4 at 13, 14 at 16 |
| `road-big` | `transportation` (motorway, trunk, primary; no ramps) | `#ffffff` | 8 | 1.2 at 9, 3 at 11, 7 at 13, 20 at 16 |
| `place` | `place` (suburb, quarter, neighbourhood, town) | `#2f4d37` | 11 | |

- Road widths grow exponentially with base 1.5; ends and joins are round.
- **Off:** buildings, local streets, footpaths, railways, land use, borders, points of interest, road names, house numbers, one-way arrows.
- Names: Anek Latin 500, 15 px, halo 2.5 px in `land`, at most 7 em wide, padding 14, sorted by `rank`. Text is `name:en`, then `name:latin`, then `name`. MapLibre draws them with our own font, so the style needs no `glyphs` address and loads no fonts from elsewhere.

### Names step aside

"C V Raman Nagar" once ran into a road. Tiles know nothing about our plates, so we tell them:

- Invisible icons with `icon-allow-overlap: true` sit in symbol layers **above** `place`. MapLibre places the topmost layer first, so names find these spots taken.
- One such layer runs along the big roads (`symbol-placement: line`, spacing 12). Others cover every pin and plate, the frame's edge (8 px), and the strips where the map fades (64 px at the top and 52 at the bottom; the left 640 px at 1440).
- A name may move around its point (`text-variable-anchor`: centre, left, right, top, bottom; `text-radial-offset` 1.2). If no place is free, it is left out. Small roads may pass behind a name; its halo cuts them.
- The plates' blocks move with each ping, at the end of the glide.

### Camera

- `fitBounds` around everybody who matters: rider, restaurant and door. Before there is a rider: restaurant and door.
- Padding is what keeps them out of the text. At 390 px the map is 390 × 400 and starts below the text; padding 104 top, 62 bottom, 46 left, 64 right. At 1440 px the map fills the page; padding 660 left, 220 right, 170 top, 150 bottom.
- The ground under the number is flat `land`. At 390 px the map fades in over its top 64 px. At 1440 px the left 520 px are flat, and the map fades in over the next 120.
- Zoom stays between 11 and 15.5.
- The camera stays still while all three are inside. It moves only when the rider comes within 24 px of the frame, and then just enough.
- At zoom 11 and still outside: an ink arrow at the edge of the map points to the rider, with their plate.
- People can't drag or zoom the customer's map. It always shows the right part, and a page that scrolls doesn't get stuck in it. The ops map can be moved, with buttons too.

### When things meet

Pins never hide and never move for a plate. Plates do.

1. **Order of rights:** door, then rider, then restaurant.
2. **A plate tries** right of its pin, left, below, above, above right, below left. It takes the first place that is inside the frame (8 px at the sides, 60 at the top, 24 at the bottom) and touches no pin and no other plate.
3. **No place is free:** the plate is left out. The list below the map has the same fact.
4. **Rider closer than 40 px to the restaurant:** the restaurant's ring grows into a frame (radius 25) and the rider's disc sits in its middle. Both plates stay, one above the other.
5. **Rider closer than 44 px to the door:** the door becomes a 56 px frame with the disc in it. The trail ends where positions ended.
6. **On the offer map** the pickup and the rider can lie close together while they are really far apart. There they are pushed apart along their line until they touch, by 20 px at most.
7. The rider's plate looks for its place again at every ping, never in the middle of a glide.

### The trail

- Drawn only from positions that this page has received. 6 px, ink, round.
- A gap of more than 20 s stays open. It is never bridged.
- Someone who opens the page midway sees no trail, only what comes from then on.
- **We never draw the way ahead**, because we don't know it.

The canvas uses roads for its trail, because its rider is invented. In the product the line joins real pings, 5 s apart, so it cuts corners a little.

### Without tiles

If the style or the tiles don't load within 5 s, or WebGL is missing, the map's place takes a list on flat green: door, rider, restaurant from top to bottom, with the distances between them in a straight line. "The map can't load right now. Everything else is up to date." If tiles come later, the map returns.

## Parts

| Part | States |
|---|---|
| **Button** | ink (usual), tomato (starts something live), white and white line (on red), ink line (second choice). Each: rest, hover and pressed (`ink-hover`), focus, off or busy (`off` with ink text, `disabled`, the text says what is going on) |
| **Big number** | minutes with "min"; a word when there is no number; a flat block while loading |
| **ETA line** | "At your door 8:50 pm"; with "about" when the position is old |
| **Promise line** | "On time, promised by …" / "Running 7 min late, promised by …" / "6 min after the promised …" |
| **Rider's disc** | live (tomato), old position (white, dashed), at the restaurant (in the ring), at the door (in the square), "nearest free rider" on the home page (ink) |
| **Restaurant** | ring, frame |
| **Door** | ink square with a house, frame, delivered (check) |
| **Plate** | place (white), person (ink, second line "seen 5 s ago", "was here 2 min ago"), left out |
| **Trail** | drawn, with a gap, none |
| **Steps** | done (check and time), not yet (ring and "not yet"), never (after a cancellation). The newest one is bold. Always with words |
| **Order list** | dishes with prices and total; without prices for the rider and on the board |
| **Time ruler** | see below |
| **Support's answer** | loading, answer with ruler, answer without ruler, error ("We can't look it up right now", Try again), limit reached (`RATE_LIMITED`, says when) |
| **Banner** | white "No connection" on tracking; red alert on board, ops and demo |
| **Offer block** | counting, last 5 seconds (same look; the bar is nearly gone), accepting (button busy) |
| **Order on the board** | new, preparing with a bar, over plan (hatched part), ready and waiting, ready with a rider, picked up |
| **Longest wait** | none under 1 minute, else the red slab |
| **Rider on the ops map** | free (ring), 1 order with room for more (half), full (disc), offline (cross) |
| **Order on the ops map** | in the kitchen (small white square), waiting under 1 minute (white square, "0"), waiting (red square with minutes), merged ("9 \| +4") |
| **Surge cell** | hatched, ink outline around the whole area, one plate per area |
| **Reason bar** | count and bar; no bar at 0 |
| **Loading block** | flat `park`, no shimmer, in the shape of what will come |

Only described here, not drawn on the canvas: support's loading, error and limit states, the last seconds and the busy state of an offer, a trail with a gap, the arrow at the map's edge, and the cut in the ruler. All are built; see `tracking-why-loading`, `-why-failed`, `-why-limit`, `-trail-gap` and `-arrow` in `web/screenshots`.

**The time ruler** answers "Why is it late?" together with support's text. It stands upright, 240 px high, and its scale adapts to the time between "Accepted" and "Expected".

- Marks: accepted, ready, picked up, now, promised, expected.
- The part that cost the most time is hatched and has the only bold label: "9 min longer than planned". `facts.delay_reason` says which part. `RESTAURANT_SLOW` hatches the time beyond `prep_minutes`; `NO_RIDER_AVAILABLE` and `RIDERS_NOT_RESPONDING` the time from ready to picked up; `RIDER_SLOW` and `RIDER_OFFLINE` the time after pickup.
- Ink, not red: it looks back.
- A label closer than 20 px to a more important one is left out. Importance: hatched part, now, expected, promised, the rest.
- A part longer than 60 minutes is cut with a visible break, or it would squeeze the rest.

## Screens

"Every 5 s" below means polling. The names of screens in brackets are files on the canvas.

### Tracking, `/orders/{id}`

390 px and 1440 px, the same content. At 1440 px the text is a column on the left.

| State | When | What changes |
|---|---|---|
| Waiting for payment (`Payment`) | `status` PLACED, `payment_status` PENDING | words instead of the number, "Pay ₹770" |
| Being prepared (`Preparing`) | ACCEPTED | no rider yet, "We look for one as soon as the food is ready" |
| Waiting for a rider (`TrackNoRider`) | READY, `rider` null | "Looking for a rider", ready since |
| On the way, on time (`OnTime`) | PICKED_UP, `eta_at` ≤ `promised_at` | |
| Late (`Main`, `Why`, `WhyHindi`) | `eta_at` > `promised_at` | promise line, "Why is it late?" |
| Two orders on one trip (`TrackTwoOrders`) | `stops_before` over 0 | "Has one other order from the same restaurant and drops it before yours". Without `batched_with`, "from the same restaurant" is left out |
| Rider on the way to the restaurant (not drawn) | READY, `rider` set | "On the way to the restaurant since 8:30 pm" |
| Paid, not accepted (not drawn) | PLACED, `payment_status` PAID. Only with `AUTO_ACCEPT_ON_PAYMENT=false` | words, "Waiting for the restaurant" |
| Rider signal lost (`SignalLost`) | `rider.stale` | white disc, "was here 2 min ago", "about" |
| Connection lost (`ConnectionLost`) | stream down for 10 s, or `navigator.onLine` false | banner, last update, white disc, support button off |
| Delivered (`TrackDelivered`) | DELIVERED | word, real time against the promise, no rider on the map. On time (not drawn): "On time, promised by 8:43 pm", and no question |
| Cancelled (`Cancelled`) | CANCELLED | word, time, no map. `REFUND_DUE`: "You had already paid ₹770 for it", and no word about a refund |
| No map, loading, no such order, our error | | `NoTiles`, `TrackLoading`, `NotFound` (403 and 404 alike), `TrackFailed` (with `request_id`) |

- **Reads** `GET /api/orders/{id}`: `status`, `payment_status`, `total`, `items[].name/quantity/price`, `pickup`, `dropoff`, `placed_at` … `cancelled_at`, `promised_at`, `batched_with`, `restaurant_id`, `rider`, `eta_seconds`, `eta_at`.
- **Follows** `GET /api/orders/{id}/track` with `fetch` and the `Authorization` header, not with `EventSource`, so no token is in an address. Events carry names, step times and `stops_before`. After a `status` or `rider_assigned` event the order is read once more, for `payment_status` and `batched_with`. While the order is PLACED that happens after every event, because a payment alone comes as nothing but a new ETA. A broken stream starts again after 1 to 30 s, and the page stops following at DELIVERED and CANCELLED.
- **Asks** `POST /api/support/ask` with the order and "Why is it late?": `answer`, `facts.delay_reason`, `facts.late`, `facts.eta_seconds`. The answer is dated ("Asked at 8:40 pm"), since the number above goes on. At most 20 a minute.
- **Pays** `POST /api/payments/mock/pay`, 404 when the server has no mock payments; then hide the button.

The number is `eta_seconds` rounded up to minutes, at least 1 until delivery. Minutes late are `eta_at` − `promised_at`, rounded up; under 1 minute counts as on time.

### Home, `/`

1440 and 390 px. What a judge sees first: "Food ready. Rider found.", one line on what this is, a big "Start live demo", and links to the API docs (`/docs`) and the GitHub repo. The map behind it is a picture of the idea, and none of its riders is real, so none is red.

States, drawn at 390 px and the same at 1440: ready, starting (`HomeStarting`), the demo is switched off (`HomeOff`, the 404 of eval actors), start failed (`HomeFailed`, with the message for the error code).

- `POST /api/eval/actors`: ids and tokens of the demo's accounts.
- The button creates the accounts and the order here, so that a failure shows here, and then opens `/demo`.

### Sign in, `/login`

Not on the canvas. For registered accounts, made of the parts above: a 52 px word, two square fields with a 2 px ink line, one ink button. It returns to the page that asked for it.

### Demo, `/demo`

1440 px. Customer, restaurant, rider and ops side by side, following one order through six stages: placed, preparing, offered, to the restaurant, on the way, delivered. "Your turn" marks the column with the next button. The last line of every column is the last call that changed something, a POST with its real address and its status, because the judges came for the API. It stays until the next one. Asking, the stream and the riders' positions come every few seconds, so they show only while there is no such call. Ops only asks.

States: the six stages (`Demo` can be clicked through), starting (`Starting`), nobody accepts (`DemoNoRider`), no answer (`DemoFailed`).

Not drawn:

| State | What it shows |
|---|---|
| The next offer, after one ran out or was taken back | the new offer, and under it "The offer ran out at 8:39 pm, so the next nearest rider is asked now." |
| Delivered | a band under the header: "Delivered in 3 min 30 s", the time of every step, "Start again", API docs, GitHub repo |
| Cancelled | the same band, without times |
| Asleep, after 15 minutes without a press | the red banner with "Go on". Until then the riders are offline |
| The server forgot the order, or gives out no accounts | one word, one line, one button |

- **"Play it for me"** stands next to "End demo" and presses the buttons after pauses that leave time to read. Then it says "Take over". Any press by the visitor takes over too.
- **"Open full screen"** in every column opens the role's own page in a new tab, with its token in the fragment. A rider opened this way (`by=demo`) never uses the browser's position: this page keeps moving the rider, and tells that tab where.
- **The stage comes from the server**, never from a script. So a press in another tab, a reload and an expired offer all end in the right place.
- **Under 1024 px** one column at a time, with the four roles as tabs, and a bar with "3 of 6: Offered" for the stages. The tabs follow the turn. A tab that somebody chose stays for 10 s.
- **1024 to 1439 px:** four columns, the stages on a second line, and the seconds of an offer at 128 px.
- The counts of ops are those of all test accounts, so other people's demos are in them. This order stands first.

- The same calls as the four screens, with four tokens: `POST /api/orders`, `POST /api/payments/mock/pay`, `POST /api/orders/{id}/status`, `POST /api/riders/{id}/location`, `GET …/offers`, `POST …/accept`, `GET …/track`, `GET /api/ops/delays`, `GET /api/ops/surge`.
- The server chooses the rider. So the page polls the offers of all riders that it created, and the rider column shows whoever was asked.
- The page moves the rider by sending positions, every 5 s, along a line between the points.

### Rider, `/rider`

390 px. One question per screen and one huge button.

| State | When |
|---|---|
| New offer (`Offer`) | the first of `offers` |
| No offers (`Waiting`) | `offers` empty and no order |
| Offer missed (`Missed`) | `expires_at` passed, or accept answered `OFFER_EXPIRED` |
| Offer taken back (`TakenBack`) | the offer vanished before `expires_at`, or accept answered `OFFER_NOT_AVAILABLE` |
| To the restaurant, to the customer (`ToRestaurant`, `ToCustomer`) | own order READY, or PICKED_UP |
| Two orders (`RiderTwoOrders`) | two own open orders |
| Offline (`Offline`) | no ping got through for 60 s |
| Loading, no position (`RiderLoading`, `RiderFailed`) | first answers pending; the browser gives no location |
| Share your position (not drawn) | first visit. It says why, and only "Go online" makes the browser ask |
| The same, opened with a link that isn't the demo's (not drawn) | in bold, before the reason: "This page was opened with a link. Your position will go to the account of whoever made it. Go online only if you trust them." An earlier "Go online" in this tab doesn't count. A link of the demo never uses the browser's position |
| An offer that goes with the order they have (not drawn) | `batched_with` on the offer: one more line |
| Two pickups (not drawn) | two own orders READY |
| Positions don't arrive (not drawn) | `LOCATION_STORE_UNAVAILABLE`: the fault is ours, not the phone's. With an order the trip stays, and only the line on top says so |
| No answer from the server (not drawn) | nothing has loaded, "Try now" |

- `GET /api/riders/{id}/offers` every second: `offer_id`, `expires_at`, `distance_m`, `pickup`, `dropoff`, `batched_with`.
- `POST …/accept`, `POST …/decline`, `POST /api/orders/{id}/status` with PICKED_UP or DELIVERED.
- `POST /api/riders/{id}/location` every 5 s, from the browser's own position.
- `GET /api/orders` for the open orders: `items[].name/quantity`, `ready_at`, `picked_up_at`, `pickup`, `dropoff`, `batched_with`.
- Pickup to drop is a straight line, calculated here, and the screen says so.
- The countdown uses the server's clock: `expires_at` against the `Date` header of the last answer, not the phone's time.
- Two orders: carried ones first, then in the order in which they were accepted. The rider may do otherwise. Two stops at one place are one mark, with both codes on its plate.
- On a tablet or a desktop: the same column, 390 px wide, in the middle.

### Restaurant board, `/restaurant`

1024 px, for a tablet on the wall of a kitchen. Four columns: New, Preparing, Ready, Picked up. The order that has waited longest for a rider also takes the whole width on top, in red, with its minutes at 128 px. It is one order, never two.

States: orders (`Board`), none (`Empty`), loading (`BoardLoading`), not up to date (`BoardFailed`: the old board stays, its buttons are off).

Not drawn: "Cancel order 9C1A?" in the place of the order's buttons, with "Yes, cancel it" and "Keep it", which has the focus; "Accept" on a paid order that is still PLACED (only with `AUTO_ACCEPT_ON_PAYMENT=false`); no answer at all. Under 1024 px it is two columns and under 480 px one: the longest wait, then Preparing, Ready, New, Picked up.

- `GET /api/orders` every 5 s: `id`, `status`, `payment_status`, `items[].name/quantity`, `placed_at`, `accepted_at`, `ready_at`, `picked_up_at`, `rider_id`.
- `POST /api/orders/{id}/status` with READY ("Food is ready") or CANCELLED. Cancelling asks once more.
- `GET /api/restaurants`: `name`, `prep_minutes`.
- Waiting is now − `ready_at` while `rider_id` is null.

### Ops, `/ops`

1440 px, dense and calm. The city map on the left; on the right the orders that wait for a rider, longest first, the late orders by reason, and the surging cells.

**100 riders can't all be red, so none is.** A rider's shape says how much they carry. Red is left for orders that have waited over 1 minute. Red squares that would touch become one, with the longest wait and how many more. Surge is a pattern, not a colour. An order on the road has no mark of its own: it is its rider.

States: busy (`Ops`), nothing open (`Quiet`), loading (`OpsLoading`), no rider positions (`OpsFailed`: riders leave the map and their counts become "?", the rest goes on).

Not drawn: surge switched off, no answer at all, and the line about leftovers: "3,000 open orders are older than 60 minutes and not shown." They are not on the map, in the list or in the counts. Under 1024 px it is one column: the numbers, waiting orders, reasons, surge, and the map last.

Riders are drawn on one canvas above the map, not as 500 elements. Red squares and plates are elements.

- `GET /api/orders?status=…&recent=true`, all pages, as admin or viewer: `leftovers`, and of each order `id`, `status`, `ready_at`, `rider_id`, `restaurant_id`, `pickup`.
- `GET /api/ops/delays?recent=true`: `counts`, `since`, `complete`.
- `GET /api/ops/surge` every 2 s: `cells[].lat/lng/demand/supply/ratio/surging`, `measured_at`, `enabled`. "2 free slots" is `supply`.
- `GET /api/ops/riders`: online riders, and offline ones who hold an order that is no leftover, 2,000 at most.

## What the API was missing

Numbers 1 to 11 are built: `restaurant_name`, `rider_name`, `prep_minutes`, `rider_assigned_at` and `stops_before` on orders, names on offers, step times in events, `facts.delay_reasons`, `?status=READY,PICKED_UP`, `GET /api/ops/riders`, and the role `viewer` with `POST /api/eval/viewer`. The list as it was:

| # | Missing | Needed by | |
|---|---|---|---|
| 1 | `restaurant_name` on orders | tracking, rider, ops. `GET /api/restaurants` has names, but it is a list in pages with no route for one restaurant | must |
| 2 | `rider_name` on orders, and in `rider` of the track events | tracking, board | must |
| 3 | `restaurant_name` on offers | rider | must |
| 4 | A read-only route for admins with all riders: `id`, `name`, `lat`, `lng`, `updated_at`, `online`, `load`, `capacity`, e.g. `GET /api/ops/riders`. Redis keeps the last position of a silent rider for an hour (`rider:{id}`), enough for the crosses | ops | must |
| 5 | A token for ops in the demo. Admins exist only through `ADMIN_EMAIL`, and `/api/eval/actors` gives none. A role that may only read `/api/ops/*` and orders is safer than an admin token on a public page | demo | must |
| 6 | A `status` filter on `GET /api/orders`, for more than one status | ops, board, rider. Today a client pages through finished orders to find the open ones | must for ops |
| 7 | `prep_minutes` on orders, as it was when the order was accepted | the ruler, the board | should |
| 8 | `rider_assigned_at` on orders | the ruler: it can't separate waiting for a rider from waiting for their arrival | should |
| 9 | The minutes of each reason for the customer. `/api/ops/delays` has `reasons[].minutes`, support's `facts` only the name of the reason | the ruler | should |
| 10 | Whether the other order of a batch is done. The customer has only its id in `batched_with`, and may not read it | tracking: "drops it before yours" has to vanish after that stop | should |
| 11 | Step times in the `status` event | tracking: saves one `GET` per status | could |
| 12 | `customer_name` or a short code on orders. We show the first 4 characters of the id, which can collide | board, rider | could |
| 13 | A stream for restaurants, for riders and for ops | today they poll, which the limit of 30,000 reads a minute allows | could |
| 14 | Earlier positions of an order's rider | a trail for someone who opens the page midway. We chose to do without | won't |

Not a field, but needed:

- **Security headers for the pages.** Done, in `internal/httpapi/pages.go`. Tiles need `connect-src https://tiles.openfreemap.org` and MapLibre's images `img-src 'self' data: blob:`. Its worker comes from our own server, so `worker-src 'self'` is enough.
- **`EVAL_MODE=true` and `MOCK_PAYMENTS=true`** on the server that shows the demo.
- **A public GitHub repository**, or the link on the home page is a 404 for the judges.
- An outage of OpenFreeMap takes the map away, not the page.

## What differs from the canvas

Each picture was put next to its artboard, at its drawn size.

| What | Why |
|---|---|
| Names of places sit a few pixels elsewhere | MapLibre chooses their place from what is around them at that moment |
| "was here at 8:39" where `ConnectionLost` has 8:40 | the last position is from 8:39:55, and a time is never rounded up |
| Distances without a map are 0.1 km off (`NoTiles`) | they are calculated from the positions. The canvas has invented ones |
| The trail joins pings, so it cuts corners | as this document says |
| A rider who is too far away even at zoom 11 gets the arrow, and the camera stays with door and restaurant | the canvas has no picture of it |
| 480 to 1023 px: phone layout, and on the home page a part of the large picture | not drawn. Below 480 px the small one grows with the page |
| 1024 to 1439 px: the map's padding shrinks from 660 and 220 px to 560 and 120 at least | with the drawn padding, 144 px would be left for the map at 1024 |
| 1440 px without tiles: the list stands in the text column, on flat green | not drawn |
| The support answer and the banner at 1440 px are as wide as the column | not drawn |
| **Demo:** "Play it for me", "Open full screen" and the band after delivery | asked for later than the canvas |
| **Demo:** 3 riders online, and other codes and streets | the canvas has 10. Our demo creates 3, enough for two expired offers |
| **Demo:** the last call that changed something has its whole address, on up to three lines. Calls that only ask are shortened, `GET …/offers · 200` | the canvas has one line. What a judge wants to try needs its ids, and the rest is only there to show that something happens |
| **Ops:** buttons for zooming and for the whole city on the map | the canvas moves nothing. Without them the map can't be used with a keyboard |
| **Ops:** the map's own names, and which red squares are merged | they follow from the zoom and the size of the window |
| **Rider:** distances in steps of 10 m under 1 km | the canvas says "670 m" too. Tracking keeps its steps of 50 m |
| Boxes on the map are 99.9% opaque | Chromium leaves the map out behind opaque ones, and draws it mirrored next to them |
| Someone with the wrong role sees "This page is for riders" and who they are signed in as | not drawn |

## How it was checked

What is built: `web/e2e` opens every state at 360, 390, 768, 1024, 1440 and 1920 px, looks for sideways scrolling, and runs axe at 390 and 1440 px. `keyboard.spec.ts` uses rider, board, ops and demo without a mouse, and `demo.spec.ts` plays the demo on a real server. `make web-e2e` does it all, in Chromium. `browsers.yml`, started by hand, runs the same in Firefox and WebKit.

Ops with 500 riders who all move, on an Apple M5 at 1440 px and double density: 62.5 frames a second over 20 s, half of the time with somebody dragging the map; 99% of the frames took 18 ms or less, the longest 30 ms. `FPS=1 TILES=live make web-e2e ARGS=fps.spec.ts` measures it.

The canvas:


All artboards were rendered in Chrome and looked at. In the canvas's own runtime, served from a laptop, every one loads without an error, a missing picture or anything outside its frame. A script measured the 52 new ones: no text under 12 px, no texts or plates on top of each other, no contrast under 4.5, nothing pressable under 44 px. The map pictures come from MapLibre with live OpenFreeMap tiles and the style above.

Not checked: a real phone in the sun, and a screen reader. The maps on the canvas are still pictures.
