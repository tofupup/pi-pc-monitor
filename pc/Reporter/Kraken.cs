using Microsoft.Extensions.Logging;

namespace PcMonitor;

/// <summary>One status report's values. One the Kraken can't measure is null.</summary>
sealed record KrakenReading(float? LiquidTempC, float? PumpRpm, float? RadiatorFanRpm);

/// <summary>
/// Listens to the Kraken's status reports on a timer of its own, so no other sensor
/// can hold it up. It never writes to the Kraken (ADR 0004): a request of its own
/// would queue a reply for FanControl too, and make FanControl's readings late.
/// </summary>
sealed class Kraken : IDisposable
{
    static readonly TimeSpan Interval = TimeSpan.FromSeconds(1);

    /// <summary>How long each turn listens: most of a second, so turns don't overlap.</summary>
    static readonly TimeSpan ListenFor = TimeSpan.FromMilliseconds(900);

    /// <summary>
    /// The Kraken sends a status report about once a second, and now and then skips
    /// one, so a reading up to 3 s old is still current.
    /// </summary>
    static readonly TimeSpan MaxAge = TimeSpan.FromSeconds(3);

    /// <summary>
    /// How many turns, one a second, pass between attempts to open it, and how many
    /// may go without a fresh reading before it's reopened.
    /// </summary>
    const int RetryTurns = 5;

    readonly Func<IHidDevice?> _open;
    readonly TimeProvider _clock;
    readonly ILogger _log;
    readonly Lock _turn = new();
    readonly ITimer _timer;

    IHidDevice? _device;
    long _heardAt;
    int _turnsToOpen, _silentTurns;
    Problem? _problem;
    bool _stopped;

    volatile Received? _last;

    sealed record Received(KrakenReading Reading, long At);

    public Kraken(Func<IHidDevice?> open, TimeProvider clock, ILogger log)
    {
        _open = open;
        _clock = clock;
        _log = log;
        _timer = clock.CreateTimer(_ => Tick(), null, TimeSpan.Zero, Interval);
    }

    /// <summary>The newest reading, or null if there's none up to 3 s old.</summary>
    public KrakenReading? Current =>
        _last is { } last && _clock.GetElapsedTime(last.At) <= MaxAge ? last.Reading : null;

    void Tick()
    {
        // A read that's still going takes this turn too.
        if (!_turn.TryEnter())
            return;
        try
        {
            if (!_stopped)
                TakeTurn();
        }
        finally
        {
            _turn.Exit();
        }
    }

    void TakeTurn()
    {
        if (_device is null && (--_turnsToOpen > 0 || !Open()))
            return;
        try
        {
            if (Listen(_device!))
            {
                _silentTurns = 0;
                if (_problem is not null)
                    _log.LogInformation("The Kraken can be read again");
                _problem = null;
            }
            else if (_clock.GetElapsedTime(_heardAt) > MaxAge)
                Failed(Problem.Silent, "it sent no status reports", null, reopen: ++_silentTurns >= RetryTurns);
        }
        catch (Exception e)
        {
            // Thrown from a timer, it would end the process. A Kraken that's gone throws here.
            Failed(Problem.Gone, e.Message, e, reopen: true);
        }
    }

    /// <summary>Opens the Kraken, and says whether it could.</summary>
    bool Open()
    {
        try
        {
            _device = _open();
        }
        catch (Exception e)
        {
            Failed(Problem.Unopenable, e.Message, e, reopen: true);
            return false;
        }
        if (_device is null)
        {
            Failed(Problem.Gone, "it isn't connected", null, reopen: true);
            return false;
        }
        // Nothing is heard before it's open, so the silence counts from here.
        _heardAt = _clock.GetTimestamp();
        return true;
    }

    /// <summary>
    /// Takes every report that arrives in this turn, and keeps the newest status,
    /// timed when it was read. Says whether a status came.
    /// </summary>
    bool Listen(IHidDevice device)
    {
        var heard = false;
        var start = _clock.GetTimestamp();
        while (ListenFor - _clock.GetElapsedTime(start) is var left && left > TimeSpan.Zero
               && device.Read(left) is { } report)
            if (Parse(report) is { } reading)
            {
                _heardAt = _clock.GetTimestamp();
                _last = new(reading, _heardAt);
                heard = true;
            }
        return heard;
    }

    /// <summary>
    /// Null unless it's a status report: <c>75 01</c>, the reply to whoever asked,
    /// or <c>75 02</c>, which the Kraken sends unasked. Both have the same layout.
    /// The offsets are liquidctl's kraken3.py's, checked on the real Kraken (#18, #34).
    /// </summary>
    static KrakenReading? Parse(byte[] report)
    {
        if (report is not [0x75, 0x01 or 0x02, ..] || report.Length < 25)
            return null;
        var liquid = (report[15] * 10 + report[16]) / 10f;
        return new(
            // What it sends when its firmware can't measure the liquid.
            report[15] == 0xFF && report[16] == 0xFF ? null : liquid,
            report[17] | report[18] << 8,
            report[23] | report[24] << 8);
    }

    /// <summary>
    /// Logged once for each kind of problem, whatever its message says: unplugging
    /// it gives one message when the read fails, and another when it isn't there.
    /// </summary>
    enum Problem { Gone, Unopenable, Silent }

    void Failed(Problem problem, string detail, Exception? e, bool reopen)
    {
        _last = null;
        if (_problem != problem)
            _log.LogWarning(e, "The Kraken can't be read: {Problem}", detail);
        _problem = problem;
        if (reopen)
            Close();
    }

    void Close()
    {
        _turnsToOpen = RetryTurns;
        _silentTurns = 0;
        var device = _device;
        _device = null;
        try
        {
            device?.Dispose();
        }
        catch (Exception e)
        {
            _log.LogDebug(e, "The Kraken wasn't closed cleanly");
        }
    }

    /// <summary>Stops, after any read in progress, and closes the Kraken.</summary>
    public void Dispose()
    {
        _timer.Dispose();
        lock (_turn)
        {
            _stopped = true;
            Close();
        }
    }
}
