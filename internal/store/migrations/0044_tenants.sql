-- Who rents a part of a building, with their own meters.
CREATE TABLE building_tenants (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    resource_id   uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    workspace_id  uuid REFERENCES workspaces(id) ON DELETE SET NULL, -- whose people see it
    name          text NOT NULL,
    place         text NOT NULL DEFAULT '',
    area          double precision NOT NULL DEFAULT 0, -- m²
    starts        date NOT NULL,
    ends          date,                                -- the last day
    meters        jsonb NOT NULL DEFAULT '[]'
);
CREATE INDEX building_tenants_idx ON building_tenants(resource_id);
CREATE INDEX building_tenants_workspace_idx ON building_tenants(workspace_id) WHERE workspace_id IS NOT NULL;

-- Each day of a tenant, while it is one.
CREATE TABLE tenant_days (
    tenant_id  uuid NOT NULL REFERENCES building_tenants(id) ON DELETE CASCADE,
    day        date NOT NULL,
    open       boolean NOT NULL,   -- the building
    known      real NOT NULL,      -- hours for which every meter has readings
    fuels      jsonb NOT NULL,     -- kWh by fuel
    outside    double precision,
    PRIMARY KEY (tenant_id, day)
);
CREATE INDEX tenant_days_day_idx ON tenant_days(day);
