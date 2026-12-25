-- Takes one token from a bucket, if there is one. A full bucket holds a minute's
-- worth, and it fills up evenly.
-- KEYS: the bucket   ARGV: requests per minute
-- Returns: 1 or 0, tokens left, ms until the next token, ms until the bucket is full.
-- KEYS[1] is gone once the bucket would be full, so a missing one is full.
local time = redis.call('TIME')
local now = time[1] * 1000 + time[2] / 1000
local limit = tonumber(ARGV[1])
local perMs = limit / 60000
local b = redis.call('HMGET', KEYS[1], 'tokens', 'at')
local tokens = limit
if b[1] then
  tokens = math.min(limit, tonumber(b[1]) + math.max(0, now - tonumber(b[2])) * perMs)
end
local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end
local full = math.ceil((limit - tokens) / perMs)
redis.call('HSET', KEYS[1], 'tokens', string.format('%.6f', tokens), 'at', string.format('%.3f', now))
redis.call('PEXPIRE', KEYS[1], math.max(1, full))
return {allowed, math.floor(tokens), math.max(0, math.ceil((1 - tokens) / perMs)), full}
