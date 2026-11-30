using LibreHardwareMonitor.Hardware;
using Microsoft.Extensions.Logging;

namespace PcMonitor;

/// <summary>The real sensors. Needs Administrator or SYSTEM, and PawnIO.</summary>
sealed class LibreHardwareMonitorSensors : ISensors, IDisposable
{
    readonly Computer _computer = new()
    {
        IsCpuEnabled = true,
        IsGpuEnabled = true,
        IsMemoryEnabled = true,
        // Must stay off, so that it never opens the Kraken (ADR 0004).
        IsControllerEnabled = false,
    };
    readonly HashSet<Identifier> _failing = [];
    readonly ILogger _log;

    public LibreHardwareMonitorSensors(ILogger log)
    {
        _log = log;
        _computer.Open();
    }

    public IReadOnlyDictionary<string, float?> Read()
    {
        var readings = new Dictionary<string, float?>();
        foreach (var hardware in _computer.Hardware)
            Read(hardware, readings);
        return readings;
    }

    void Read(IHardware hardware, Dictionary<string, float?> readings)
    {
        try
        {
            hardware.Update();
        }
        catch (Exception e)
        {
            // Its sensors still hold their old values, so leave them all out.
            if (_failing.Add(hardware.Identifier))
                _log.LogWarning(e, "{Hardware} can't be read", hardware.Name);
            return;
        }
        if (_failing.Remove(hardware.Identifier))
            _log.LogInformation("{Hardware} can be read again", hardware.Name);

        foreach (var sensor in hardware.Sensors)
            readings[sensor.Identifier.ToString()] = sensor.Value;
        foreach (var sub in hardware.SubHardware)
            Read(sub, readings);
    }

    public void Dispose() => _computer.Close();
}
