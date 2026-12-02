using HidSharp;

namespace PcMonitor;

/// <summary>
/// A real HID device, shared with whatever else has it open. Only read: every open
/// handle gets every report, so reading takes nothing from FanControl.
/// </summary>
sealed class HidSharpDevice : IHidDevice
{
    const int NzxtVendor = 0x1E71, KrakenEliteRgbV2 = 0x3012;

    readonly HidStream _stream;
    readonly byte[] _buffer;

    HidSharpDevice(HidStream stream, int reportLength)
    {
        _stream = stream;
        _buffer = new byte[reportLength];
    }

    /// <summary>The Kraken, or null if there isn't one.</summary>
    /// <exception cref="IOException">There is one, but it can't be opened.</exception>
    public static IHidDevice? OpenKraken()
    {
        var found = false;
        foreach (var device in DeviceList.Local.GetHidDevices(NzxtVendor, KrakenEliteRgbV2))
        {
            found = true;
            // Before it's opened, so a failure here leaves no handle open.
            var reportLength = device.GetMaxInputReportLength();
            if (device.TryOpen(out HidStream stream))
                return new HidSharpDevice(stream, reportLength);
        }
        return found ? throw new IOException("it's connected, but can't be opened") : null;
    }

    public byte[]? Read(TimeSpan timeout)
    {
        // HidSharp's shortest wait is 1 ms.
        _stream.ReadTimeout = Math.Max(1, (int)timeout.TotalMilliseconds);
        try
        {
            return _buffer[.._stream.Read(_buffer)];
        }
        catch (TimeoutException)
        {
            return null;
        }
    }

    public void Dispose() => _stream.Dispose();
}
