using System.Net;
using System.Net.Sockets;
using System.Security.Cryptography;
using Microsoft.Extensions.Logging;

namespace PcMonitor;

public sealed record ReporterOptions
{
    public required string ConfigPath { get; init; }
    public required string Version { get; init; }
    /// <summary>Called once the config is known to be good, because opening is slow.</summary>
    public required Func<ISensors> OpenSensors { get; init; }
    /// <summary>Opens the Kraken, or gives null if there isn't one. Tried again when it's gone.</summary>
    public required Func<IHidDevice?> OpenKraken { get; init; }
    public required TimeProvider Clock { get; init; }
    public required ILogger Log { get; init; }
}

/// <summary>The running Reporter. It sends a Report at once, then one a second.</summary>
public sealed class Reporter : IDisposable
{
    const int Schema = 1;

    /// <summary>About what fits one Ethernet frame.</summary>
    const int LargeReport = 1400;

    static readonly TimeSpan Interval = TimeSpan.FromSeconds(1);

    readonly ReporterOptions _options;
    readonly Config _config;
    readonly ISensors _sensors;
    readonly Kraken _kraken;
    readonly string _runId = RandomNumberGenerator.GetHexString(16, lowercase: true);
    readonly Socket _socket = new(AddressFamily.InterNetwork, SocketType.Dgram, ProtocolType.Udp);
    readonly Lock _turn = new();
    readonly ITimer _timer;

    IPEndPoint? _kiosk;
    long _seq;
    bool _large;
    string? _readError, _sendError;
    bool _stopped;

    /// <exception cref="ConfigException">The config can't be used.</exception>
    public static Reporter Start(ReporterOptions options) => new(options);

    Reporter(ReporterOptions options)
    {
        _options = options;
        _config = Config.Load(options.ConfigPath);
        _sensors = options.OpenSensors();
        _kraken = new Kraken(options.OpenKraken, options.Clock, options.Log);
        _timer = options.Clock.CreateTimer(_ => Tick(), null, TimeSpan.Zero, Interval);
    }

    void Tick()
    {
        // A slow read makes the next Report late, rather than sending two at once.
        if (!_turn.TryEnter())
            return;
        try
        {
            if (!_stopped)
                Send(BuildReport().ToDatagram());
        }
        catch (Exception e)
        {
            // Thrown from a timer, it would end the process.
            _options.Log.LogError(e, "Report not sent");
        }
        finally
        {
            _turn.Exit();
        }
    }

    Report BuildReport()
    {
        // Read first: it can take a while, and sent_at is when the Report is sent.
        var stats = ReadStats();
        // After the other sensors, which can take a while, so it's no older than it need be.
        if (_kraken.Current is { } kraken)
            stats = stats with
            {
                LiquidTempC = kraken.LiquidTempC,
                PumpRpm = kraken.PumpRpm,
                RadiatorFanRpm = kraken.RadiatorFanRpm,
            };
        return new(Schema, _config.Token, _runId, ++_seq, _options.Clock.GetUtcNow().UtcDateTime,
            _options.Version, stats, []);
    }

    Stats ReadStats()
    {
        try
        {
            var stats = Stats.From(_sensors.Read());
            _readError = null;
            return stats;
        }
        catch (Exception e)
        {
            if (_readError != e.Message)
                _options.Log.LogWarning(e, "The sensors can't be read");
            _readError = e.Message;
            return new Stats();
        }
    }

    void Send(byte[] datagram)
    {
        var large = datagram.Length > LargeReport;
        if (large && !_large)
            _options.Log.LogWarning("Report is {Bytes} bytes, over {Limit}", datagram.Length, LargeReport);
        _large = large;

        try
        {
            _kiosk ??= new IPEndPoint(Lookup(_config.Hostname), _config.Port);
            _socket.SendTo(datagram, _kiosk);
            _sendError = null;
        }
        catch (SocketException e)
        {
            if (_sendError != e.Message)
                _options.Log.LogWarning("Can't send to {Host} port {Port}: {Error}", _config.Hostname, _config.Port, e.Message);
            _sendError = e.Message;
        }
    }

    static IPAddress Lookup(string host) =>
        Dns.GetHostAddresses(host, AddressFamily.InterNetwork) is [var first, ..]
            ? first
            : throw new SocketException((int)SocketError.HostNotFound);

    /// <summary>Stops, after any Report being sent, and closes the sensors.</summary>
    public void Dispose()
    {
        _timer.Dispose();
        try
        {
            lock (_turn)
            {
                _stopped = true;
                _socket.Dispose();
                _sensors.Dispose();
            }
        }
        finally
        {
            _kraken.Dispose();
        }
    }
}
