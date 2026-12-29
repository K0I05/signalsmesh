-- The JoinNonce of a device's last join accept. LoRaWAN 1.0.4 has it count
-- up with every join, and a device may refuse one that is not higher than
-- the last it accepted.
ALTER TABLE lorawan_devices ADD COLUMN join_nonce integer NOT NULL DEFAULT 0;

-- Devices that joined before this got random values, which were not kept.
-- They go on from 0xFF0000: higher than 255 of 256 random values, with
-- 65535 joins left, about as many as a device has DevNonces for.
UPDATE lorawan_devices SET join_nonce = 16711680 WHERE cardinality(dev_nonces) > 0;
