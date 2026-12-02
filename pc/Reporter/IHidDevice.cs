namespace PcMonitor;

/// <summary>
/// An open HID device that can only be read: the Kraken's hardware edge, faked in
/// tests. Reading throws once the device is gone. There is no way to write to it,
/// so the Reporter can't disturb FanControl (ADR 0004).
/// </summary>
public interface IHidDevice : IDisposable
{
    /// <summary>
    /// The next input report, report id first, waiting up to the timeout for one.
    /// Null if none came. With a zero timeout, only one that's already queued.
    /// </summary>
    byte[]? Read(TimeSpan timeout);
}
