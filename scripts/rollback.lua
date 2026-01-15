-- rollback.lua
-- Atomic rollback operation: restores reserved stock and deletes reservation.
--
-- KEYS[1] = stock key (e.g., "flash_sale:stock:iphone15")
-- KEYS[2] = reservation key (e.g., "flash_sale:reservation:{uuid}")
--
-- Returns:
--   1 = success (stock restored, reservation deleted)
--  -1 = reservation not found (already expired or committed)

local stock_key = KEYS[1]
local reservation_key = KEYS[2]

-- Get reservation data
local reservation_data = redis.call('GET', reservation_key)

if reservation_data == false then
    return -1
end

-- Parse amount from JSON (simple pattern matching for {"amount":N})
-- We use a simple string match since Lua in Redis doesn't have JSON library by default
local amount = string.match(reservation_data, '"amount":(%d+)')
if amount == nil then
    -- Fallback: try to parse the whole thing as a number (legacy format)
    amount = tonumber(reservation_data)
    if amount == nil then
        return -1
    end
else
    amount = tonumber(amount)
end

-- Atomically restore stock and delete reservation
redis.call('INCRBY', stock_key, amount)
redis.call('DEL', reservation_key)

return 1
