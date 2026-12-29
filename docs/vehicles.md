# Vehicles: where they are, and which roads they plowed

Trucks, vans and plows on the map, their trips and stops, and a record of when each road was last plowed and salted, by whom and with how
much.

![Six vehicles on the map, two of them plowing](images/vehicles.png)

The places, vehicles and roads in these pictures are made up, and the trackers are simulated. Nobody has tried this with a real tracker
yet.

## Add a vehicle

Open **Vehicles** and press **Add vehicle**. How its position gets here depends on what is in it:

| In the vehicle | How |
| --- | --- |
| A Teltonika GPS tracker | It connects to your server itself. Type its IMEI, the 15 digits on its label, and set the tracker to send to your server over TCP, with Codec 8 or 8 Extended. The administrator turns this on [with one setting](../README.md#vehicles) |
| Another make, or a phone | Through [Traccar](https://www.traccar.org), a free server that knows hundreds of makes. Under **Integrations**, add one with the source **Traccar**, and put its URL into Traccar's configuration file: `forward.url`, with `forward.type` set to `json`. Its vehicles then come by themselves |
| Your own program or box | Add the vehicle without an IMEI, and send `latitude` and `longitude` with the token you get, like [any other device](devices.md) |

A device you have already can become a vehicle too: pick it in the form.

> **Keep the port for trackers private.** A tracker says who it is with its IMEI and nothing else, so anyone who knows the number and
> reaches the port could send false positions. Use the private network (APN or VPN) of your SIM cards, and TLS where the tracker can.

### Plow and spreader

Under **What is wired to the tracker**, say what each input means. The form shows the last value of every input, so lift and lower the
plow once and see which number changes.

![An input for the plow, one for the spreader, and one for the rate](images/vehicle-form.png)

- **Plow down** and **Spreader on** are contacts. Tick *on when the input is 0* for a switch that works the other way round.
- **Spread rate** is in kg for each km driven. For an analog input, give the number to multiply it with.
- Spreader controllers that report over Traccar or their own service can send the same readings: `plow.down`, `spreader.on`,
  `spreader.rate`, `spreader.liquid_rate` (L per km) and `spreader.material`.

## What a vehicle did

Click a vehicle to see a day of it: the way it went, its trips and the stops between them. Click a trip to see it alone. **Download as
CSV** gives the list to a spreadsheet.

![A day of a plow truck with its trips](images/vehicle-day.png)

A trip ends when the vehicle stood for 5 minutes, or sent nothing for 15.

## When was this road plowed?

The tab **Road service** colours each road by how long ago it was plowed or treated. Choose how often it should be.

![Roads plowed in the last 4 hours in green](images/road-service.png)

It needs the roads: assets with the label `kind=road-segment` and a line ([how to draw one](highway-corridor.md)). For a one-way road, add
the server attribute `oneway` with the value `true`.

- A road counts once 80 % of it was served, in both directions unless it is one-way. The time shown is that of the oldest part.
- A drive along the road counts, one across it does not. A road next to it, going the same way less than about 30 m away, can be taken for
  it: GPS is no better than that.
- Positions that come late, after a time without a connection, are put in where they belong.
- All vehicles of the workspace count, and those of the workspaces inside it and around it. So a contractor in a workspace of its own
  inside yours serves your roads.

Click a road for its record: each pass, the vehicle, the direction, the km plowed, and the material.

![The passes over one road](images/road-passes.png)

### An alarm for a road that waits

Each road has the readings `service.hours_since_plowed` and `service.hours_since_treated`. Make an [alarm rule](alarms.md) for assets with
the label `kind=road-segment`, such as `service.hours_since_plowed` above 4. A road that was never plowed as a whole has no such reading,
and nothing older than 7 days counts.

## Who sees it

Members of the workspace see its vehicles. Where a truck is also tells where its driver is, so think about who is a member, and about the
rules for that where you are. A [share](sharing.md) can be for the position alone, for a time only, and end by itself; the plate, the
tracker and the record of the roads stay with you.

## Try it without a truck

```sh
smctl truck-sim --imei 356307042441013 --path "44.650,-63.570 44.662,-63.585 44.670,-63.610" --history 3h
```

plays the tracker of a plow truck that drives along the path and back. Add a vehicle with that IMEI first, with input 1 as **Plow down**, 2
as **Spreader on** and 9 as **Spread rate** times 0.1.

## Not here

Planning routes, sending drivers to jobs, fuel and maintenance, and scoring how people drive.
