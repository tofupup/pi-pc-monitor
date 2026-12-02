using System.Text.Json.Nodes;

namespace PcMonitor.Tests;

public sealed class ReportTests : IDisposable
{
    readonly Harness _h = new();

    public void Dispose() => _h.Dispose();

    static readonly string[] MustHaves =
        ["cpu_temp_c", "cpu_load_pct", "gpu_temp_c", "gpu_load_pct", "ram_used_gb"];

    static readonly string[] Kraken = ["liquid_temp_c", "pump_rpm", "radiator_fan_rpm"];

    static JsonObject Example(string name) =>
        JsonNode.Parse(File.ReadAllText(Path.Combine(AppContext.BaseDirectory, "examples", name + ".json")))!.AsObject();

    /// <summary>
    /// An example as the Reporter can send it so far: it doesn't read the other
    /// Stats or Drives yet, and the run id is random.
    /// </summary>
    static JsonObject ExampleSoFar(string name, JsonObject received)
    {
        var example = Example(name);
        example["run_id"] = received["run_id"]!.DeepClone();
        example["seq"] = 1;
        var stats = example["stats"]!.AsObject();
        foreach (var stat in stats.Select(s => s.Key).Except([.. MustHaves, .. Kraken]).ToList())
            stats[stat] = stat == "drives" ? new JsonArray() : null;
        return example;
    }

    static void AssertSame(JsonNode want, JsonNode got) =>
        Assert.True(JsonNode.DeepEquals(want, got), $"want {want.ToJsonString()}\n got {got.ToJsonString()}");

    [Fact]
    public void TheReportMatchesTheValidExample()
    {
        var got = _h.Start().Receive();

        AssertSame(ExampleSoFar("valid", got), got);
    }

    [Fact]
    public void UnreadableStatsMatchTheAllNullExample()
    {
        _h.Sensors.Readings = [];
        _h.Kraken.Connected = false;

        var got = _h.Start().Receive();

        AssertSame(ExampleSoFar("all-null", got), got);
    }

    public static TheoryData<string, string> Sensors => new()
    {
        { "/amdcpu/0/temperature/2", "cpu_temp_c" },
        { "/amdcpu/0/load/0", "cpu_load_pct" },
        { "/gpu-nvidia/0/temperature/0", "gpu_temp_c" },
        { "/gpu-nvidia/0/load/0", "gpu_load_pct" },
        { "/ram/data/0", "ram_used_gb" },
    };

    [Theory]
    [MemberData(nameof(Sensors))]
    public void AStatThatCannotBeReadIsNullAndTheOthersStay(string sensor, string stat)
    {
        _h.Start().Receive();
        foreach (var unreadable in new float?[] { null, float.NaN, float.PositiveInfinity })
        {
            _h.Sensors.Readings[sensor] = unreadable;
            var stats = _h.NextSecond()["stats"]!;
            Assert.Null(stats[stat]);
            Assert.All(MustHaves.Where(s => s != stat), s => Assert.NotNull(stats[s]));
        }
    }

    [Fact]
    public void AFailedReadGivesNullsAndReportsGoOn()
    {
        _h.Start().Receive();

        _h.Sensors.Failure = new InvalidOperationException("driver gone");
        var failed = _h.NextSecond()["stats"]!;
        Assert.All(MustHaves, s => Assert.Null(failed[s]));
        _h.NextSecond();
        Assert.Single(_h.Log.Warnings);

        _h.Sensors.Failure = null;
        var back = _h.NextSecond()["stats"]!;
        Assert.All(MustHaves, s => Assert.NotNull(back[s]));
    }

    [Theory]
    [MemberData(nameof(Sensors))]
    public void ReadingsAreRawAndUnsmoothed(string sensor, string stat)
    {
        _h.Start().Receive();
        foreach (var v in new[] { 30.125f, 95.875f, 0.0625f })
        {
            _h.Sensors.Readings[sensor] = v;
            Assert.Equal(v, _h.NextSecond()["stats"]![stat]!.GetValue<float>());
        }
    }

    [Fact]
    public void OneReportIsSentEverySecond()
    {
        _h.Start();
        for (var seq = 1; seq <= 3; seq++)
        {
            var report = _h.Receive();
            Assert.Equal(seq, report["seq"]!.GetValue<int>());
            Assert.Equal($"2026-11-30T13:05:{6 + seq:00}.123Z", report["sent_at"]!.GetValue<string>());

            _h.Clock.Advance(TimeSpan.FromMilliseconds(999));
            Assert.False(_h.ReportWaiting);
            _h.Clock.Advance(TimeSpan.FromMilliseconds(1));
        }
    }

    [Fact]
    public void TheRunIdIsRandomPerStart()
    {
        var first = _h.Start().Receive()["run_id"]!.GetValue<string>();
        Assert.Matches("^[0-9a-f]{16}$", first);

        // Same config, port and clock, so only chance can tell the runs apart.
        _h.Stop();
        var second = _h.Start().Receive()["run_id"]!.GetValue<string>();
        Assert.NotEqual(first, second);
        Assert.Equal(second, _h.NextSecond()["run_id"]!.GetValue<string>());
    }

    [Fact]
    public void ALargeReportIsSentWithOneWarning()
    {
        // Every Report is as long as this one, plus the rest of the version.
        using var probe = new Harness();
        var room = 1400 - probe.Start(version: "").ReceiveRaw().Length;

        Assert.Equal(1400, _h.Start(version: new string('1', room)).ReceiveRaw().Length);
        Assert.Empty(_h.Log.Warnings);

        using var large = new Harness();
        Assert.Equal(1401, large.Start(version: new string('1', room + 1)).ReceiveRaw().Length);
        Assert.Contains("1401 bytes", Assert.Single(large.Log.Warnings));
        large.NextSecond();
        Assert.Single(large.Log.Warnings);
    }

    [Fact]
    public void AfterAStopNothingIsSentAndTheSensorsAreClosed()
    {
        _h.Start().Receive();

        _h.Stop();
        var reads = _h.Kraken.Reads;
        // Long enough for a closed Kraken to be opened again.
        for (var i = 0; i < 6; i++)
            _h.Clock.Advance(TimeSpan.FromSeconds(1));

        Assert.False(_h.ReportWaiting);
        Assert.Equal(1, _h.Sensors.Closes);
        Assert.Equal(1, _h.Kraken.Closes);
        Assert.Equal(1, _h.Kraken.OpenAttempts);
        Assert.Equal(reads, _h.Kraken.Reads);
    }

    [Fact]
    public void TheKrakenIsClosedEvenWhenTheSensorsCannotBe()
    {
        _h.Start().Receive();
        _h.Sensors.CloseFailure = new IOException("stuck");

        Assert.Throws<IOException>(_h.Stop);
        _h.Sensors.CloseFailure = null;

        Assert.Equal(1, _h.Kraken.Closes);
    }
}
