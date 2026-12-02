using System.Text.Json.Nodes;

namespace PcMonitor.Tests;

public sealed class KrakenTests : IDisposable
{
    readonly Harness _h = new();
    readonly ManualResetEventSlim _released = new();

    public void Dispose()
    {
        _released.Set();
        _h.Dispose();
        _released.Dispose();
    }

    static readonly byte[] Reply = FakeKraken.Status(31.2, 2100, 800, kind: 0x01);
    static readonly byte[] Unasked = FakeKraken.Status(25.9, 1500, 600, kind: 0x02);

    /// <summary>The next Report's Kraken Stats, liquid, pump and fan, as JSON.</summary>
    string Next() => Values(_h.Receive()["stats"]!);

    static string Values(JsonNode stats) =>
        string.Join(" ", new[] { "liquid_temp_c", "pump_rpm", "radiator_fan_rpm" }
            .Select(s => stats[s]?.ToJsonString() ?? "null"));

    /// <summary>
    /// The Report after next. A Report and a Kraken turn due at the same moment run
    /// in either order, so a change the Kraken sees shows for sure only a second later.
    /// </summary>
    string SecondAfterNext()
    {
        NextSecond();
        return NextSecond();
    }

    /// <summary>
    /// Moves the clock to when the next Report is due. A Kraken read that waits
    /// moves it too, so this isn't always a whole second.
    /// </summary>
    string NextSecond()
    {
        _seconds++;
        _h.Clock.Advance(_h.Clock.Start.AddSeconds(_seconds) - _h.Clock.GetUtcNow());
        return Next();
    }
    int _seconds;

    const string AllNull = "null null null";
    const string EverySecond = "34.8 2688 970";

    [Fact]
    public void NothingCanBeWrittenToTheKraken() =>
        Assert.Equal(["Read"], typeof(IHidDevice).GetMethods().Select(m => m.Name));

    [Fact]
    public void AllThreeStatsComeFromTheNewestStatusReport()
    {
        _h.Kraken.EverySecond = null;
        _h.Kraken.Queue(Unasked);
        _h.Kraken.Queue(Reply);
        _h.Start();
        Assert.Equal("31.2 2100 800", Next());

        _h.Kraken.EverySecond = FakeKraken.Status(40, 0, 65535);
        Assert.Equal("40 0 65535", SecondAfterNext());
    }

    [Theory]
    [InlineData(0x01)]
    [InlineData(0x02)]
    public void BothTheReplyAndTheUnaskedReportAreStatus(byte kind)
    {
        _h.Kraken.EverySecond = null;
        _h.Kraken.Queue(FakeKraken.Status(31.2, 2100, 800, kind));
        _h.Start();

        Assert.Equal("31.2 2100 800", Next());
    }

    [Fact]
    public void OtherAndShortReportsAreSkipped()
    {
        _h.Kraken.EverySecond = null;
        byte[] otherKind = [.. Unasked], otherChannel = [.. Unasked];
        otherKind[0] = 0x11;
        otherChannel[1] = 0x03;
        _h.Kraken.Queue(Reply);
        var delay = 0;
        foreach (var report in new[] { otherKind, otherChannel, Unasked[..24], [0x75], [] })
            _h.Kraken.Queue(report, TimeSpan.FromMilliseconds(++delay));
        _h.Start();

        Assert.Equal("31.2 2100 800", Next());
    }

    [Fact]
    public void AReadingCountsUntilItIsOver3SecondsOld()
    {
        _h.Kraken.EverySecond = null;
        _h.Kraken.Queue(Reply);
        _h.Start();
        Assert.Equal("31.2 2100 800", Next());

        for (var i = 0; i < 3; i++)
            Assert.Equal("31.2 2100 800", NextSecond());
        Assert.Equal(AllNull, NextSecond());
    }

    [Fact]
    public void ItsAgeCountsFromWhenItArrived()
    {
        _h.Kraken.EverySecond = null;
        // Arrives half way through the first second, before the first Report.
        _h.Kraken.Queue(Reply, TimeSpan.FromMilliseconds(500));
        _h.Start();
        Assert.Equal("31.2 2100 800", Next());

        // Reports now go at half seconds: the reading is 3 s old at the third.
        for (var i = 0; i < 3; i++)
        {
            _h.Clock.Advance(TimeSpan.FromSeconds(1));
            Assert.Equal("31.2 2100 800", Next());
        }
        _h.Clock.Advance(TimeSpan.FromSeconds(1));
        Assert.Equal(AllNull, Next());
    }

    [Fact]
    public void SilenceGivesNullWithOneWarningUntilAStatusArrives()
    {
        _h.Start();
        Assert.Equal(EverySecond, Next());

        _h.Kraken.EverySecond = null;
        for (var i = 0; i < 3; i++)
            Assert.Equal(EverySecond, NextSecond());
        Assert.Empty(_h.Log.Warnings);
        Assert.Equal(AllNull, NextSecond());
        Assert.Equal(AllNull, NextSecond());
        Assert.Contains("no status", Assert.Single(_h.Log.Warnings));

        _h.Kraken.EverySecond = Unasked;
        Assert.Equal("25.9 1500 600", SecondAfterNext());
        Assert.Contains("read again", Assert.Single(_h.Log.Infos));

        _h.Kraken.EverySecond = null;
        for (var i = 0; i < 4; i++)
            NextSecond();
        Assert.Equal(2, _h.Log.Warnings.Count);
    }

    [Fact]
    public void AKrakenSilentFor5SecondsPastTheAgeLimitIsReopened()
    {
        _h.Kraken.EverySecond = null;
        _h.Start();

        // Silent from the start: past 3 s at the 4th second, reopened at the 8th.
        for (var i = 0; i < 7; i++)
            NextSecond();
        Assert.Equal(0, _h.Kraken.Closes);
        NextSecond();
        Assert.Equal(1, _h.Kraken.Closes);

        // Opened again 5 s later, and given as long again.
        _h.Kraken.EverySecond = Unasked;
        for (var i = 0; i < 4; i++)
            Assert.Equal(AllNull, NextSecond());
        Assert.Equal(1, _h.Kraken.OpenAttempts);
        NextSecond();
        Assert.Equal(2, _h.Kraken.OpenAttempts);
        Assert.Equal("25.9 1500 600", NextSecond());
    }

    [Fact]
    public void AReopenedKrakenThatStaysSilentIsNotLoggedAsRecovered()
    {
        _h.Kraken.EverySecond = null;
        _h.Start();

        // Reopened at the 8th second and opened again at the 13th: still silent.
        for (var i = 0; i < 20; i++)
            Assert.Equal(AllNull, NextSecond());
        Assert.Equal(2, _h.Kraken.OpenAttempts);
        Assert.Empty(_h.Log.Infos);
        Assert.Single(_h.Log.Warnings);
    }

    [Fact]
    public void AnUnpluggedKrakenIsNullAtOnceLoggedAndRetriedEvery5Seconds()
    {
        _h.Start();
        Next();

        _h.Kraken.Connected = false;
        Assert.Equal(AllNull, SecondAfterNext());
        Assert.Contains("device gone", Assert.Single(_h.Log.Warnings));
        Assert.Equal(1, _h.Kraken.Closes);

        // Gone at the 1st second, tried again at the 6th and the 11th.
        for (var i = 0; i < 3; i++)
            Assert.Equal(AllNull, NextSecond());
        Assert.Equal(1, _h.Kraken.OpenAttempts);
        NextSecond();
        Assert.Equal(2, _h.Kraken.OpenAttempts);

        _h.Kraken.Connected = true;
        for (var i = 0; i < 4; i++)
            Assert.Equal(AllNull, NextSecond());
        NextSecond();
        Assert.Equal(3, _h.Kraken.OpenAttempts);
        Assert.Equal(EverySecond, NextSecond());
        // Not there when tried again is the same problem as gone, so not logged again.
        Assert.Single(_h.Log.Warnings);
    }

    [Fact]
    public void AMissingKrakenIsLoggedOnceAndTheOtherStatsStay()
    {
        _h.Kraken.Connected = false;
        _h.Start();
        var stats = _h.Receive()["stats"]!;
        Assert.Equal(AllNull, Values(stats));
        Assert.NotNull(stats["cpu_temp_c"]);

        for (var i = 0; i < 12; i++)
            NextSecond();
        Assert.Equal(3, _h.Kraken.OpenAttempts);
        Assert.Contains("Kraken", Assert.Single(_h.Log.Warnings));
    }

    [Fact]
    public void AKrakenThatCannotBeOpenedIsLoggedAndRetried()
    {
        _h.Kraken.OpenFailure = new IOException("in use");
        _h.Start();
        Assert.Equal(AllNull, Next());
        Assert.Contains("in use", Assert.Single(_h.Log.Warnings));

        _h.Kraken.OpenFailure = null;
        for (var i = 0; i < 4; i++)
            Assert.Equal(AllNull, NextSecond());
        Assert.Equal(EverySecond, SecondAfterNext());
    }

    [Fact]
    public void AReadingOver3SecondsOldIsNullWhenAReadIsHeldUp()
    {
        _h.Start();
        Next();

        _h.Kraken.OnRead = () => _h.Clock.Hang(_released);
        for (var i = 0; i < 3; i++)
            Assert.Equal(EverySecond, NextSecond());
        Assert.Equal(AllNull, NextSecond());
    }

    [Fact]
    public async Task AHungSensorReadDoesNotHoldUpTheKraken()
    {
        _h.Start();
        Next();
        var reads = _h.Kraken.Reads;

        _h.Sensors.OnRead = () => _h.Clock.Hang(_released);
        // A Kraken held up behind the sensors would hang the clock, so time is limited.
        await Task.Run(() =>
        {
            for (var i = 0; i < 3; i++)
                _h.Clock.Advance(TimeSpan.FromSeconds(1));
        }, TestContext.Current.CancellationToken).WaitAsync(TimeSpan.FromSeconds(10), TestContext.Current.CancellationToken);

        Assert.False(_h.ReportWaiting);
        // Each turn reads its second's report, then finds nothing more.
        Assert.Equal(reads + 6, _h.Kraken.Reads);
    }

    [Fact]
    public async Task ReportsThatNeverStopEndEachTurnInTime()
    {
        _h.Kraken.Flooded = true;

        var stats = await Task.Run(() => _h.Start().Receive()["stats"]!, TestContext.Current.CancellationToken).WaitAsync(TimeSpan.FromSeconds(10), TestContext.Current.CancellationToken);

        Assert.Equal("1 2 3", Values(stats));
    }

    [Theory]
    [InlineData(0xFF, 0xFF, "null 2688 970")]
    // Only both bytes at FF mean it can't be measured.
    [InlineData(0xFF, 0x00, "255 2688 970")]
    [InlineData(0x00, 0xFF, "25.5 2688 970")]
    public void ALiquidTemperatureTheKrakenCannotMeasureIsNullAndTheOthersStay(byte whole, byte tenths, string want)
    {
        var report = FakeKraken.Status(0, 2688, 970);
        (report[15], report[16]) = (whole, tenths);
        _h.Kraken.EverySecond = report;
        _h.Start();

        Assert.Equal(want, Next());
    }
}
