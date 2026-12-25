# web

The pages, built into the binary with `go:embed` (ARCHITECTURE section 2). [DESIGN.md](DESIGN.md) decides how they look. Needs Node 22.12 or newer.

```sh
make dev                                   # the whole server, pages included
make web-dev BASE_URL=http://localhost:8080   # the pages alone, with reloading
make web-test                              # types, lint, unit tests
make web-e2e BASE_URL=http://localhost:8080   # Playwright against a running server
```

| Folder | |
|---|---|
| `src/api` | calls, the stream client, the token, and types generated from `openapi.yaml` |
| `src/lib` | minutes and times in words, money, distances, addresses of pages |
| `src/ui` | buttons, marks, page frames |
| `src/tracking`, `src/map` | the tracking page. `view.ts`, `ruler.ts`, `place.ts`, `trail.ts` and `camera.ts` are rules without a screen, with unit tests |
| `src/home`, `src/demo` | the home page and the script behind its button |
| `e2e` | browser tests. `shots.spec.ts` takes the pictures in `screenshots` |
| `src/fonts` | cut from the originals by `scripts/fonts.sh`; licence in `public/fonts/OFL.txt` |
