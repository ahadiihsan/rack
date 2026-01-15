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

-- Parse amount from JSON using cjson
-- cjson is available in standard Redis Lua environment
local amount = 0
if string.find(reservation_data, "^{") then
    local ok, data = pcall(cjson.decode, reservation_data)
    if ok and data["amount"] then
        amount = tonumber(data["amount"])
    else
        return -1
    end
else
    -- Fallback: try to parse the whole thing as a number (legacy format compatibility)
    amount = tonumber(reservation_data)
    if amount == nil then
        return -1
    end
end

-- Atomically restore stock and delete reservation
redis.call('INCRBY', stock_key, amount)
redis.call('DEL', reservation_key)

return 1
