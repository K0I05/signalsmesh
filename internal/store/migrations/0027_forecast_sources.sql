-- Weather forecasts other than that of road_weather, for a place each: a
-- point of its grid, or a device that has a forecast of its own.
CREATE TABLE forecast_points (
    source   text NOT NULL,
    cell     text NOT NULL,
    due      timestamptz NOT NULL,          -- when to ask again
    issued   timestamptz,                   -- when the forecast was made
    place    text NOT NULL DEFAULT '',      -- whose it is, such as an airport
    weather  jsonb,                         -- null: there is none
    problem  text NOT NULL DEFAULT '',
    fails    int NOT NULL DEFAULT 0,        -- tries in a row
    PRIMARY KEY (source, cell)
);

ALTER TABLE road_stations ADD COLUMN source text NOT NULL DEFAULT ''; -- the forecast in use

-- How far off the forecast air temperature was.
ALTER TABLE road_scores
    ADD COLUMN air_n   int NOT NULL DEFAULT 0,
    ADD COLUMN air_off double precision NOT NULL DEFAULT 0;
