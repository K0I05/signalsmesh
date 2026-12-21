-- Phase 6d: LoRaWAN ADR, Class C and multi-server dedup.

ALTER TABLE lorawan_devices
    ADD COLUMN class text NOT NULL DEFAULT 'A' CHECK (class IN ('A', 'C')),
    -- network-side MAC state (ADR history and settings), owned by the server
    ADD COLUMN mac_state jsonb NOT NULL DEFAULT '{}'::jsonb;

-- Recently seen radio frames, so that when several servers hear the same
-- frame (through different gateways) only one of them handles it.
CREATE UNLOGGED TABLE lorawan_frames (
    hash    bytea PRIMARY KEY,
    seen_at timestamptz NOT NULL DEFAULT now()
);
