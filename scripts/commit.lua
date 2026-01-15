-- commit.lua
-- Atomic commit operation: deletes reservation key to finalize the transaction.
-- The stock was already deducted during reserve, so commit just removes the reservation.
--
-- KEYS[1] = reservation key (e.g., "flash_sale:reservation:{uuid}")
--
-- Returns:
--   1 = success (reservation was deleted)
--  -1 = reservation not found (already expired or committed)

local reservation_key = KEYS[1]

-- Check if reservation exists and delete atomically
local deleted = redis.call('DEL', reservation_key)

if deleted == 0 then
    return -1
end

return 1
