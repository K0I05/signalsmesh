# Irrigation: when to water, and how much

The server counts the water that is left in the soil of a field, day by day: what the crop uses, what rain and watering bring. With the
weather forecast for the next seven days it says when the field needs water and how many millimetres. If the field has a valve, a person can
order the water there and then. The valve opens, closes by itself, and the water meter shows whether the water came.

**The server never waters by itself.** Each order is made by a person.

![A potato field that needs water tonight, with the reason, what is left in the soil, and the days to come](images/water-field.png)

The farm and its weather in these pictures are made up, and its valve is simulated. **It has not been tried on a real field or with a real
valve yet**, so compare it with your own eyes and a spade for some weeks before you rely on it.

## What you need

- **A field** on the page **Fields** ([how](fields-and-frost.md#add-a-field)), with a crop from the list or your own values.
- **Nothing more to start with.** The public weather forecast stands in for a station. Rain then comes from the forecast too, and showers
  miss fields: enter what your own gauge caught.
- **Better: a weather station at the field** with a rain gauge. Humidity, wind and sunlight make the count better still.
- **To order water:** a valve or an irrigation controller that takes a command with a duration, see [below](#what-the-valve-must-do).
- **To check it:** a water meter, and a probe in the soil.

## Set up a field

1. Open the field and press **Water settings**.
2. Enter the day on which the crop was **planted**, or began to grow in spring. The count begins on that day with soil that is full. If you
   start in the middle of the season, enter a day on which you know how the soil was. After a day of heavy rain it is full: nothing missing.
3. Choose the **soil**. If a soil test gave you other numbers, enter them under **Crop, soil and station in detail**.
4. Say **how the field gets water**. Sprinklers lose some to wind and sun, so not all of it gets to the roots. The start values, 75 % for
   sprinklers, 90 % for drip lines and 60 % for furrows, are rough: a system in good order may do better.
5. Enter how many **mm an hour** it gives. Put a few cups in the field, let the water run for an hour, and measure how high it stands.
6. Choose the **valve**, the **water meter** and the **soil probe**, if there are any. Give fields that share a pump the same pump name.
   They are then watered one after another.

![The water settings of a field](images/water-setup.png)

## Read the advice

| | What it means |
| --- | --- |
| **Enough water** | The field needs none for as long as the forecast goes, about a week |
| **Next water on ...** | The evening on which to water |
| **Water ... tonight** | Tomorrow the crop would begin to use less than it could |
| **Water is overdue** | It already does |

The headline also says what happens **if the rain in the forecast does not come**. If rain is due on the day after, the amount leaves room for it.

The chart shows the water that is left within reach of the roots. The upper dotted line is soil that is full, and below the dashed red line the
crop suffers. That line moves: on a hot day a crop needs wetter soil to keep up than on a cool one. While roots grow deeper, they reach more water, so the upper line rises.

### Rain and water by hand

Press a day in the table, or **Enter rain or water by hand**, to put in what your own gauge caught, or water that you gave without an
order. Enter the water as it was given; the server takes off what does not get to the roots.

### The probe and the count

A probe is shown beside the count, but does not change it, because a probe sees one spot, and a stone or a wheel track can make
it wrong. If the two drift far apart, the page says so. Dig a small hole and look. If the probe is right, press **Count from the probe**.

## Order water

Press **Order water** on the field, or **Water ... fields** on the page **Fields** to do all that need it at once.

![Ordering water for tonight, with how long it takes](images/water-order.png)

You choose when it starts, which is 9 in the evening unless you change it, when less is lost to sun and wind, and how much. It needs permission to send
commands to the valve. What happens then:

1. **When it is time**, the server sends the valve the order with the number of seconds. If enough rain fell since you ordered, it leaves
   it out and says so. If the server was off at that time and comes back more than half an hour late, the order is dropped, not
   caught up with.
2. **The valve closes by itself** after those seconds. A lost connection or a stopped server cannot leave it open.
3. **Afterwards** the meter is compared with the order. Next to nothing means that something is wrong, and raises an alarm. Much less points to a
   blocked filter or low pressure, much more to a leak. What the meter counted goes into the count.

While the water runs, the page has a button to **stop** it.

![The water is on, with the time at which it ends](images/water-running.png)

[Tags and interlocks](devices.md) of the valve count here too: a valve that is tagged out is not opened.

> **Frost sprinklers are something else.** An order ends after its time. To protect blossoms from frost, sprinklers must run until the ice has
> melted, and stopping early does more harm than good. Do not use watering orders for that.

## What the valve must do

The device gets the command `water` with the parameter `seconds`, over MQTT, HTTP or LoRaWAN ([commands](devices.md)). Both names can be changed in the settings,
and the time can be in minutes. The device, or the controller in front of the valve, must

- open the valve and **count the time down itself**,
- close it at the end, also when it has lost the connection,
- close it at once for `0`,
- **start the time anew** when the same command comes again, not add to it,
- answer that it did so. Without an answer the order counts as failed at the end, unless the meter shows the water.

Test this before you leave a field alone: order two minutes of water, unplug the network, and see that the valve closes.

## Be warned

Install the starter pack **Irrigation**. It brings alarms for a field that needs water tonight, one that is too dry, watering that went
wrong and a silent valve or probe, and this dashboard:

![The dashboard of the starter pack](images/water-dash.png)

Give the valve the label `kind=irrigation-valve`, the meter `kind=irrigation-meter` and the probe `kind=soil-probe`. To get a text or a call, see
[Alarms by text and call](alarm-calls.md).

## How it is counted

The method is that of the [Irrigation and Drainage Paper 56](https://www.fao.org/4/x0490e/x0490e00.htm) of the Food and Agriculture
Organization of the United Nations (FAO), which most irrigation services build on. Our tests repeat its worked examples.

- **Evaporation** of a lawn, from temperature, humidity, wind and sunlight (Penman-Monteith). What a station does not measure is taken from the
  forecast, or worked out as the paper says. If the station's wind is not measured at 2 m, enter its height.
- **The crop** uses more or less than a lawn, depending on its age. Those numbers, the depth of the roots, and how much of the water may be used
  come from the paper. So do the lengths of the growth stages, but for blueberries, strawberries, alfalfa and pasture, where they are our own
  start. They differ by place and variety, so set them to what you see.
- **The soil** holds an amount for each metre of depth, in the middle of the range that the paper gives.

## What it does not know

- **Water that runs off** a slope or hard ground. All rain counts as if it went in, but for a drizzle that dries at once.
- **Water from below.** Where the water table is near the roots, the field needs less.
- **Salt** in the soil or the water, which needs more.
- **How wet the surface is.** The numbers of the crop are the paper's averages, for a mild climate and usual watering. In a dry and windy place, or with
  frequent light watering, a crop uses more.
- **Differences within a field.** It counts for the field as a whole.
- **Your water licence.** It does not check how much you may take.

There is no program that waters every third day without anyone looking. That is on purpose.

## Try it without a field

`smctl farm-sim` sets up a small farm. Its potato field has a valve, a meter and a soil probe, and needs water tonight:

```sh
smctl packs install irrigation my-workspace
smctl farm-sim my-workspace --at 45.10,-64.40
```

Order a few millimetres with the start **Now**, and watch the valve and the meter. Leave the program running, or the valve goes silent.

The settings, streams and requests are in the [reference](../README.md#irrigation).
