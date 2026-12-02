# The Reporter reads the Kraken itself, by listening only

FanControl, running as a service from boot, controls the Kraken's pump and radiator fans, and the Reporter only reads them. The Kraken sends every report to every open handle on the device. LibreHardwareMonitor's Kraken code, which FanControl uses, sends a status request and takes the first status reply in its queue without ever clearing that queue. So any other program that asks the Kraken for status queues an extra reply in FanControl's handle each time, and FanControl's liquid temperature falls behind until its queue is full: about 100–170 s on this PC, enough that its fans didn't respond to a CPU load (#34). The Reporter therefore never writes to the Kraken. It listens on its own handle and takes the newest status report: `75 01`, the reply to FanControl's request, or `75 02`, which the Kraken sends by itself about once a second. Both carry liquid temperature, pump and radiator fan speed at the same offsets. A reading over 3 s old is `null`, never repeated, because `75 02` now and then skips a second.

## Considered Options

- **LibreHardwareMonitor's Kraken support:** no extra code, but it sends status requests of its own, which make FanControl late, and its own readings go stale in the same way.
- **Request and reply, as liquidctl does it:** clear the queue, send `74 01`, take the first `75 01` after it. This was the first design. Its own readings are always fresh, but each request makes FanControl late: beside FanControl alone, FanControl's lag grew from 0 to 171 s in about 7 minutes (#34).
- **Ask only when nothing has been heard for a while:** FanControl normally polls, but any short gap would add a reply to its queue that stays there until FanControl restarts.
- **Read the values from FanControl:** FanControl has no official way to read values out. The community plugins that do it reach into FanControl's internals and say they may break at any time, and they tie the Reporter to FanControl being up.
- **Fix LibreHardwareMonitor upstream so it clears the queue:** the right fix in the long run and worth offering, but it doesn't help until FanControl ships it, and the Reporter shouldn't send requests even then.

## Consequences

- If the Reporter embeds LibreHardwareMonitor, its Kraken support stays switched off so it never opens the Kraken. Its read-only access to the motherboard's fan chip is safe alongside FanControl, which takes the same system-wide lock and whose settings it never writes.
- The Reporter has no way to write to the Kraken: its device interface can only be read. No start-up sequence, request, speed or control mode is ever sent.
- Checked on the real PC with throwaway tools (#34). With camless stopped, FanControl's liquid temperature matched the Kraken's every second through a CPU load while a listen-only Reporter ran. With nothing polling, `75 02` kept coming, its pump and fan speeds changed at once when FanControl let go, and its liquid temperature rose 28.3 → 29.3 °C through a 90 s load.
- Other software that polls the Kraken also makes FanControl late. camless, which drives the Kraken's LCD for KrakenDial, sends `74 01` every second, and with it running FanControl's liquid temperature was about 102 s late. Nothing the Reporter does can fix that; the owner stopped using camless.
- The earlier gap, where liquid temperature stayed at one value for about three minutes with FanControl not running (#18), was with request and reply. The later `75 02` check covered only 90 s of load with nothing polling, so a long run without FanControl is still unchecked.
