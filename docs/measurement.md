# Measurement and calibration

For tanks, pumps, flow meters and other instruments in a plant: how to turn what they send into numbers you can use, how to notice
a broken sensor, and how to keep track of calibrations.

SignalsMesh reads these instruments through the [edge node](devices.md#the-edge-node), from a [PLC](devices.md#plcs) or over Modbus, OPC UA or
BACnet. All of this has been tried with simulated PLCs only, not with real instruments.

## A 4-20 mA signal

Most transmitters send 4 mA for the low end of their range and 20 mA for the high end. The input card of the PLC makes a count of it.
Take three things from the PLC's documentation and the transmitter's label:

1. the count at 4 mA and at 20 mA, for example 0 and 27648
2. what those ends mean, for example 0 and 5 m
3. the address of the input

```yaml
points:
  - {stream: level, address: IW64, type: int, signal: {raw: [0, 27648], range: [0, 5]}}
```

Run `smedge check -config my-edge.yaml` and compare the value with the display of the transmitter.

If the program of the PLC works out the level already, you can read that instead. Read the count as well if you want to know about broken wires: many programs
go on with a value such as -25 %.

## Notice a broken sensor

A healthy transmitter never sends 0 mA. When a wire breaks or the transmitter fails, the current goes to 3.6 mA or less, or to 21 mA or more.
SignalsMesh then stores **no level**, rather than a wrong one, and sets `level.fault`:

| `level.fault` | Meaning |
| --- | --- |
| 0 | all is well |
| 1 | too low: a broken wire, or a transmitter that reports a fault |
| 2 | too high: a short circuit, or a transmitter that reports a fault |

To be told, open **Alarms**, press **New rule**, and choose the stream `level.fault`, above 0.

A chart shows a gap for that time, and tiles keep the last good level with its age.

## The volume in a tank

A level is not a volume, unless the tank has straight walls. Copy the lines of the tank's table, from low to high:

```yaml
  - stream: volume
    address: IW64
    type: int
    signal: {raw: [0, 27648], range: [0, 5]}
    lookup: [[0, 0], [1, 2.1], [2.5, 7.8], [4, 13.6], [5, 15.7]]     # m, m³
```

Between two lines SignalsMesh draws a straight line, so use more lines where the walls curve.

## Add up a flow

```yaml
  - stream: flow
    address: DB5.DBD8
    type: real
    cutoff: 0.5
    total: {stream: flow_total, per: h}
```

`per` is the time in the unit of the flow: `h` for m³/h, `min` for L/min, `s` for L/s. `cutoff` makes small flows 0, so that a
meter at rest does not count.

The edge node adds it up with every poll, so poll a flow that changes quickly every second or two. It does not count time when it could not read the flow. If the meter has
a counter of its own, read that one instead. Do not bill from this total.

For the total of a day or a month, make a [flow](processing.md) with the change of `flow_total`.

## Keep track of calibrations

![The Calibrations page](images/calibrations.png)

**Calibrations** in the menu lists every instrument with a recorded calibration, with what failed and what is due first on top. **Overview** says how many
have failed or are overdue. **Download** gives a list for a spreadsheet, for an auditor for example.

To record one, open the device and its **Calibration** tab, and press **Record a calibration**:

![The Calibration tab of a tank](images/calibration-tab.png)

1. Choose the stream that the instrument sends, and the day.
2. Choose the result: passed as found, adjusted and then passed, or failed.
3. Say when the next one is due. The form suggests the same time as before.
4. If you have them, add the errors before and after adjusting, who did it, and the certificate.

Press a stream to see its earlier calibrations. A growing error as found means that the instrument drifts, and that the next one should come sooner.

- An instrument shows up from its first record on. SignalsMesh does not know about those that never had one.
- **Due soon** means within 30 days.
- A failed or overdue calibration changes nothing about the readings. Where [quality checks](data-quality.md) apply to the device, the **Quality** tab can take a stream out of use.
- Editors can record and remove. The [operator log](alarms.md) says who did.
- Workspaces that a device is shared with do not see its calibrations.
