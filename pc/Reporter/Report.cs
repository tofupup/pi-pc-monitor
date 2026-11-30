using System.Text.Encodings.Web;
using System.Text.Json;

namespace PcMonitor;

/// <summary>
/// One Report (ADR 0001). Its field names and shapes are fixed by examples/reports:
/// each property is sent under its name in snake case.
/// </summary>
sealed record Report(
    int Schema,
    string Token,
    string RunId,
    long Seq,
    DateTime SentAt,
    string ReporterVersion,
    Stats Stats,
    IReadOnlyList<Alert> Alerts)
{
    static readonly JsonSerializerOptions Json = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        // The default escapes "…", "+" and more, which makes Reports bigger.
        Encoder = JavaScriptEncoder.UnsafeRelaxedJsonEscaping,
    };

    public byte[] ToDatagram() => JsonSerializer.SerializeToUtf8Bytes(this, Json);
}

/// <summary>Raw, unsmoothed readings. One that can't be read is null.</summary>
sealed record Stats
{
    public float? CpuTempC { get; init; }
    public float? CpuLoadPct { get; init; }
    public float? CpuPowerW { get; init; }
    public float? GpuTempC { get; init; }
    public float? GpuHotspotTempC { get; init; }
    public float? GpuLoadPct { get; init; }
    public float? GpuPowerW { get; init; }
    public float? GpuFanRpm { get; init; }
    public float? LiquidTempC { get; init; }
    public float? PumpRpm { get; init; }
    public float? RadiatorFanRpm { get; init; }
    public float? CaseFanRearRpm { get; init; }
    public float? CaseFanTopRpm { get; init; }
    public float? CaseFanBottomRpm { get; init; }
    public float? RamUsedGb { get; init; }
    public float? RamTempC { get; init; }
    public float? VrmTempC { get; init; }
    public IReadOnlyList<Drive> Drives { get; init; } = [];

    /// <summary>
    /// Picks the Stats out of LibreHardwareMonitor's readings, by the identifiers
    /// found on the real PC (#18).
    /// </summary>
    public static Stats From(IReadOnlyDictionary<string, float?> readings)
    {
        // JSON has no NaN or infinity.
        float? Pick(string identifier) =>
            readings.GetValueOrDefault(identifier) is float v && float.IsFinite(v) ? v : null;

        return new Stats
        {
            CpuTempC = Pick("/amdcpu/0/temperature/2"), // Core (Tctl/Tdie)
            CpuLoadPct = Pick("/amdcpu/0/load/0"),
            // Not /gpu-amd/0, which is the CPU's built-in Radeon.
            GpuTempC = Pick("/gpu-nvidia/0/temperature/0"),
            GpuLoadPct = Pick("/gpu-nvidia/0/load/0"),
            // Not /vram/data/2, which is virtual memory under the same name.
            RamUsedGb = Pick("/ram/data/0"),
        };
    }
}

sealed record Drive(string Label, float? TempC);

sealed record Alert(string Id, string Title, string Detail, string Since, bool Dismissed);
