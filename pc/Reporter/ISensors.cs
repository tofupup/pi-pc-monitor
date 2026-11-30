namespace PcMonitor;

/// <summary>
/// LibreHardwareMonitor's readings: the hardware edge, faked in tests.
/// Disposing closes the sensors.
/// </summary>
public interface ISensors : IDisposable
{
    /// <summary>
    /// Reads the sensors now. Keys are LibreHardwareMonitor's full identifiers,
    /// such as "/gpu-nvidia/0/load/0". A sensor that couldn't be read is null or
    /// absent, never an old value.
    /// </summary>
    IReadOnlyDictionary<string, float?> Read();
}
