# LoRaWAN sensors

LoRaWAN sensors send a few bytes over kilometres and run for years on a battery. A gateway hears them and passes them on over the network.

## Which way fits

| You have | Do this |
| --- | --- |
| gateways and no network server | let them talk to SignalsMesh directly, as shown here |
| The Things Network, The Things Stack or ChirpStack | keep it, and add an [integration](devices.md#integrations). Nothing below is needed |

SignalsMesh speaks LoRaWAN 1.0.x with devices of class A and C, in the regions US915 (North America) and EU868 (Europe). Class B, LoRaWAN 1.1
and other regions are not covered.

## Switch it on

Whoever runs the server sets two things and starts it again:

```sh
SIGNALSMESH_LORAWAN_ADDR=:1700
SIGNALSMESH_LORAWAN_REGION=US915     # or EU868
```

It also needs `SIGNALSMESH_SECRET_KEY`, because the keys of the devices are stored encrypted, and gateways must reach UDP port 1700. With the
Docker setup, open that port as well. The page **LoRaWAN** says when it is off.

## Add a gateway

1. Open **LoRaWAN** and press **Add gateway**. You need to be an admin of the workspace.
2. Enter its EUI, 16 characters that stand on its label or in its settings, and a name.
3. In the gateway, set the packet forwarder (Semtech UDP) to the address of the server and port 1700. If it speaks LoRa Basics
   Station instead, enter `wss://your-server/lns`.

It says **online** within a minute. Gateways that are not on the list are ignored.

## Add a device

1. Under **Devices**, press **Add device** and give it a name and labels. It does not need the token that comes up.
2. Open it, choose the tab **Connection**, and under **Connect it another way** take **Over LoRaWAN**.
3. Enter what came with the sensor. Most use **Over the air (OTAA)**: DevEUI, JoinEUI (also called AppEUI) and AppKey.
4. Choose the class. **A** is for batteries; **C** is for devices with mains power that always listen.
5. Say how the bytes become readings:

   | Payload format | When |
   | --- | --- |
   | Cayenne LPP | the manual says so. Streams are called `temperature_1`, `humidity_2` and so on |
   | Fixed byte fields | the manual has a table of bytes. Write a line for each: name, first byte, type, scale |
   | Keep as hex | you do not know yet. The bytes go to the stream `payload` |

   For a sensor that sends the temperature in hundredths of a degree and then the battery in millivolts:

   ```
   temperature 0 int16 0.01
   battery 2 uint16 0.001
   ```

6. Save, and restart the sensor or press its button. The tab says **joined** when it worked.

Many sensors of one kind? Put the class and payload format in a [connection profile](devices.md#connection-profiles), and enter only the
DevEUI and key of each.

## How good is the link?

Every message also writes `lora.rssi`, the strength of the signal, and `lora.snr`, how far it stands above the noise. Put an
[alarm rule](alarms.md#make-a-rule) on them, or better, on silence. Set **Quiet after** to a bit more than two of the sensor's intervals, so
that one lost message does not count.

Devices that allow it are moved to the fastest rate and lowest power that their link carries, which saves their battery.

## Send something to a sensor

On the tab **Connection**, enter the port and the bytes and press **Queue downlink**. A class A device listens only right after it has sent
something, so the message waits until then. A class C device gets it within a second or two.

## When it does not join

| Look at | Because |
| --- | --- |
| the page **LoRaWAN** | the gateway must be online |
| DevEUI, JoinEUI and AppKey | one wrong digit is enough, and some makers print the EUIs with the bytes in reverse |
| the region | sensor, gateway and server must all have the same |
| the channels in North America | gateways listen to 8 of the 64. SignalsMesh sets up sub-band 2 on Basics Station gateways; the sensor and other gateways must use the same |
| whether it was here before | a strict device refuses to join when you deleted and added it again. Clear its join memory or give it a new AppKey |
| the distance | a sensor right beside a gateway can be too loud for it. Try a few metres away |

No gateway at hand? `smctl lorawan-sim` plays a gateway and a sensor. All settings are in the
[reference](../README.md#lorawan-network-server).
