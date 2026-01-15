-- reserve.lua
-- Atomic reserve operation: checks stock and creates reservation in a single atomic step.
--
-- KEYS[1] = stock key (e.g., "flash_sale:stock:iphone15")
-- KEYS[2] = reservation key (e.g., "flash_sale:reservation:{uuid}")
--
-- ARGV[1] = amount to reserve
-- ARGV[2] = TTL in seconds
-- ARGV[3] = reservation data (JSON: {"sku": "...", "amount": N, "created_at": "..."})
--
-- Returns:
--   1 = success
--  -1 = insufficient stock
--  -2 = stock key doesn't exist

local stock_key = KEYS[1]
local reservation_key = KEYS[2]
local amount = tonumber(ARGV[1])
local ttl = tonumber(ARGV[2])
local reservation_data = ARGV[3]

-- Check if stock key exists
local current_stock = redis.call('GET', stock_key)
if current_stock == false then
    return -2
end

current_stock = tonumber(current_stock)

-- Check if we have enough stock
if current_stock < amount then
    return -1
end

-- Atomically decrement stock and create reservation
redis.call('DECRBY', stock_key, amount)
redis.call('SET', reservation_key, reservation_data, 'EX', ttl)

return 1
