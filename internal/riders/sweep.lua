-- Removes riders last seen at or before a time. It is one script because a rider
-- who pings between a read and a delete would otherwise vanish until their next ping.
-- KEYS: geo:riders, riders:seen, riders:seeded   ARGV: cutoff_ms, limit
local stale = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', ARGV[1], 'LIMIT', 0, ARGV[2])
if #stale == 0 then return 0 end
redis.call('ZREM', KEYS[1], unpack(stale))
redis.call('ZREM', KEYS[2], unpack(stale))
redis.call('SREM', KEYS[3], unpack(stale))
return #stale
