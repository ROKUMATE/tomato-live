-- One ping, one round trip: ARCHITECTURE section 6.
-- KEYS: geo:riders, riders:seen, rider:{id}, riders:seeded   ARGV: id, lat, lng, now_ms
-- Returns 0 for a ping older than the one we have.
local id, lat, lng, now = ARGV[1], tonumber(ARGV[2]), tonumber(ARGV[3]), tonumber(ARGV[4])
local p = redis.call('HMGET', KEYS[3], 'lat', 'lng', 'ts', 'v')
if p[3] and tonumber(p[3]) > now then return 0 end
local v = tonumber(p[4] or '5.5')
if p[3] and now - tonumber(p[3]) >= 1000 and now - tonumber(p[3]) < 60000 then
  local dy = (lat - tonumber(p[1])) * 111320
  local dx = (lng - tonumber(p[2])) * 111320 * math.cos(math.rad(lat))
  local inst = math.sqrt(dx*dx + dy*dy) * 1000 / (now - tonumber(p[3]))
  if inst < 30 then v = 0.7 * v + 0.3 * inst end
end
redis.call('GEOADD', KEYS[1], lng, lat, id)
redis.call('ZADD', KEYS[2], now, id)
redis.call('SREM', KEYS[4], id)
redis.call('HSET', KEYS[3], 'lat', lat, 'lng', lng, 'ts', now, 'v', v)
redis.call('EXPIRE', KEYS[3], 3600)
redis.call('PUBLISH', KEYS[3] .. ':loc', cjson.encode({lat=lat, lng=lng, ts=now, v=v}))
return 1
