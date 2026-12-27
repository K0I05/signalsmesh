-- Forecasts of the road at weather stations.

-- What the public weather forecast says for a point of its grid. Stations
-- near each other share one.
CREATE TABLE road_weather (
    cell     text NOT NULL,        -- "latitude,longitude"
    run      timestamptz NOT NULL, -- when the forecast began
    weather  jsonb,                -- null: it does not cover this place
    PRIMARY KEY (cell, run)
);

-- How asking for it goes, for the whole install.
CREATE TABLE road_weather_state (
    id          boolean PRIMARY KEY DEFAULT true CHECK (id),
    run         timestamptz, -- the newest one there is
    checked_at  timestamptz,
    problem     text NOT NULL DEFAULT '',
    day         date,        -- of requests
    requests    int NOT NULL DEFAULT 0
);
INSERT INTO road_weather_state DEFAULT VALUES;

CREATE TABLE road_stations (
    resource_id  uuid PRIMARY KEY REFERENCES resources(id) ON DELETE CASCADE,
    cell         text,        -- of road_weather
    cell_at      timestamptz, -- since when
    hour         timestamptz, -- of the last forecast or try
    run          timestamptz, -- the public forecast it knew of
    problem      text NOT NULL DEFAULT '', -- why there is no forecast
    weather_problem text NOT NULL DEFAULT '', -- why the public one was not used
    again        boolean NOT NULL DEFAULT false, -- the setup changed
    soon         boolean NOT NULL DEFAULT false, -- ice is likely within hours
    memory       jsonb        -- how warm the ground was
);

CREATE TABLE road_forecasts (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    source       text NOT NULL, -- public or station: where its weather is from
    made_at      timestamptz NOT NULL,
    forecast     jsonb NOT NULL,
    PRIMARY KEY (resource_id, source, made_at)
);
CREATE INDEX road_forecasts_made_idx ON road_forecasts(made_at);

-- How forecasts did against what the station measured then, summed by day.
CREATE TABLE road_scores (
    resource_id  uuid NOT NULL REFERENCES resources(id) ON DELETE CASCADE,
    source       text NOT NULL,
    lead         int NOT NULL,  -- hours ahead
    day          date NOT NULL,
    n            int NOT NULL,  -- road temperatures compared
    off          double precision NOT NULL, -- sum of how far off, °C
    warm         double precision NOT NULL, -- the same with its sign
    stay_off     double precision NOT NULL, -- had the road stayed as it was
    within       int NOT NULL,  -- how many were in the range given
    cold_hit     int NOT NULL,  -- 0 °C or less, and so forecast
    cold_miss    int NOT NULL,
    cold_false   int NOT NULL,
    ice_n        int NOT NULL,  -- surface states compared
    ice_hit      int NOT NULL,
    ice_miss     int NOT NULL,
    ice_false    int NOT NULL,
    grip_n       int NOT NULL,  -- measured grips compared
    grip_off     double precision NOT NULL,
    PRIMARY KEY (resource_id, source, lead, day)
);
CREATE INDEX road_scores_day_idx ON road_scores(day);

CREATE INDEX device_attributes_road_idx ON device_attributes(resource_id) WHERE scope = 'server' AND key = 'road_forecast';
