# Winter maintenance: when to plow and salt, and why

For each of your plow and salt routes, the server works out every hour what to do in the next 24 hours: when the next round should
leave, what to spread, how much, and why. It shows what other choices would lead to, and keeps a record of the advice and of what was
done.

It only advises. Nothing here moves a truck or orders a round. Whoever is in charge of the route decides.

![A route with its advice, the reasons, and a comparison of choices](images/winter-plan.png)

The routes, places and station readings in these pictures are made up. The weather is real.

## What you need

- **Roads that are forecast stretch by stretch.** See [Road forecast for a network](road-network.md). The advice is as good as that
  forecast.
- Good to have: **vehicles with a plow or spreader contact**. See [Vehicles](vehicles.md). Then the server knows which rounds were
  done, and the next plan counts on them.

## Add a route

1. Open **Winter maintenance** in the menu and press **Add route**. You need the role editor.
2. Choose the roads in the order in which the trucks serve them.

   ![Settings of a route](images/winter-route.png)

3. Say what the road is to be like:

   | The road is to be | A stretch is bad when it has |
   |---|---|
   | Free of snow and ice | snow, slush, frost or ice |
   | At most a little loose snow, no ice | more than about 2 cm of fresh snow, or ice |
   | Snow may lie, up to about 5 cm | more than about 5 cm of fresh snow |

4. Set the lanes, the trucks and what they can spread. The time for one round is worked out from the length, the speed and the loads.
   Type it if you know better.

The first plan comes within a few minutes, and a new one every hour, as soon as its roads have their new forecast. The route is an asset with the label `kind=winter-route`. To
delete it with its record, delete it on the page **Assets**.

## Read the advice

The line on top is the next round. The list below it has all rounds of the next 24 hours, each with its reason: the weather until the
round after it, how cold the road gets, what would be on the road, and the range of the salt guide.

A round is advised when a part of the route would become bad before a round that leaves now is done. If only bridges or a few
stretches need it, the advice is for those. If most of the route needs it, it is for all of it.

**What each choice leads to** compares the advice with going now, waiting, only plowing and doing nothing. **Bad hours** are the hours
in which the route is not as you want it, on average over its length. With **Wait** you choose how long the third choice waits.

In a storm, the server may say that the weather is stronger than the trucks. Then more salt changes little, and the comparison shows
how little.

Salt is only advised where it makes a difference. If the road clears by itself as soon as it would with salt, for example because rain
warms it, the salt stays in the truck. A round for a few short parts, such as a bridge, can be worth it although the bad hours of the
whole route hardly change.

## Set your own amounts

**Salt guide** has the least and the most salt for each kind of weather and road temperature, in kg on a km of lane. The advice picks the
least, the middle or the most, whichever does nearly as much as the most. An admin can change the guide for a workspace. It
then also holds in the workspaces inside it that have none of their own.

![The salt guide](images/winter-guide.png)

The values that everybody starts with come from these places. Replace them with what your agency has approved.

| Value | From |
|---|---|
| Light snow, snow, mixed, freezing rain | US Federal Highway Administration, *Manual of Practice for an Effective Anti-icing Program*, FHWA-RD-95-202 |
| Frost | the same manual, with the temperature steps of the Missouri Department of Transportation's guide |
| Ice that lies on the road, sand, when to plow, hours between rounds | our own starting values, not from a published guide |

Below the coldest line of a kind of weather, the advice is not to salt, and to use sand if the trucks have it.

## Keep the record

Advice that is due goes into the record. Press **Follow**, **Do it differently** or **Decline** and add a note, for example why a round
was not needed. If nobody answers and nobody drives, the same advice an hour later does not add a line.

- **Vehicles** fill in what they did: how much of the route was plowed and treated, and with how much.
- **Record a round** is for a round over the whole route that no vehicle reported. The next plan counts on it.
- **Download as CSV** has all of it for reports, for example the salt that was advised and the salt that was used.

If no rounds were recorded in the last hours, each plan begins with the road as the [road forecast](road-forecast.md) has it, which
counts on the usual plowing and salting.

## Get a warning

The starter pack **Road weather station** has the rule *Plow or salt round advised within 2 hours*. Install the pack again if you had it
before. Your own changes to its rules are then replaced.

The numbers are also kept as streams of the route, for rules and dashboards of your own:

| Stream | What it is |
|---|---|
| `winter.round_soon` | 1 if a round is advised within 2 hours, else 0 |
| `winter.rounds_24h` | rounds advised in the next 24 hours |
| `winter.salt_24h` | salt for them, in t |
| `winter.bad_hours_24h` | bad hours if the advice is followed |
| `winter.bad_hours_untreated_24h` | bad hours if nothing is done |

## Who sees it

Members of the route's workspace. Sharing the asset with another workspace shares its streams, but not the plan or the record.

## What it cannot do

- **It was not checked on real roads.** The calculation follows physics and published amounts, but nobody has yet compared its advice
  with what plowing and salting did.
- It knows how much ice salt melts. It does not know that salt also loosens ice from the road, so that a plow can take it off. In
  freezing rain and on packed snow, salt may do more than it says.
- Wind that blows snow back on the road is not in it.
- It does not plan shifts, breaks or which truck goes where, and does not know how much salt is in store.
- Calcium and magnesium chloride are not in it. Salt here is sodium chloride, and brine has 23 % of it.
