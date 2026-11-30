using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using System.Text.Json.Nodes;
using Microsoft.Extensions.Logging;
using Microsoft.Extensions.Time.Testing;

namespace PcMonitor.Tests;

/// <summary>
/// A Reporter with fakes at the hardware edge, and a loopback socket where the
/// Kiosk would be.
/// </summary>
sealed class Harness : IDisposable
{
    public const string Token = "example-token";

    /// <summary>Bounds waits for real loopback I/O. Passing tests never reach it.</summary>
    const int IoTimeoutMs = 5000;

    readonly Socket _kiosk = new(AddressFamily.InterNetwork, SocketType.Dgram, ProtocolType.Udp);
    Reporter? _reporter;

    public string ConfigPath { get; } = Path.GetTempFileName();
    public FakeSensors Sensors { get; } = new();
    public FakeTimeProvider Clock { get; } = new(new DateTimeOffset(2026, 11, 30, 13, 5, 7, 123, TimeSpan.Zero));
    public FakeLog Log { get; } = new();

    public Harness()
    {
        _kiosk.Bind(new IPEndPoint(IPAddress.Loopback, 0));
        _kiosk.ReceiveTimeout = IoTimeoutMs;
    }

    public int Port => ((IPEndPoint)_kiosk.LocalEndPoint!).Port;

    public Harness Start(string version = "1.0.0", string hostname = "127.0.0.1") =>
        StartWithConfig($"hostname = \"{hostname}\"\ntoken = \"{Token}\"\nport = {Port}\n", version);

    public Harness StartWithConfig(string config, string version = "1.0.0")
    {
        File.WriteAllText(ConfigPath, config);
        return StartWithConfigFile(ConfigPath, version);
    }

    public Harness StartWithConfigFile(string path, string version = "1.0.0")
    {
        _reporter = Reporter.Start(new ReporterOptions
        {
            ConfigPath = path,
            Version = version,
            OpenSensors = Sensors.Open,
            Clock = Clock,
            Log = Log,
        });
        return this;
    }

    public JsonObject Receive() => JsonNode.Parse(ReceiveRaw())!.AsObject();

    public byte[] ReceiveRaw()
    {
        var buffer = new byte[65536];
        return buffer[.._kiosk.Receive(buffer)];
    }

    /// <summary>
    /// Whether a Report is waiting. The Reporter sends on the fake clock's own
    /// call, so one that was due is already here.
    /// </summary>
    public bool ReportWaiting => _kiosk.Available > 0;

    public JsonObject NextSecond()
    {
        Clock.Advance(TimeSpan.FromSeconds(1));
        return Receive();
    }

    public void Stop() => _reporter?.Dispose();

    public void Dispose()
    {
        Stop();
        _kiosk.Dispose();
        File.Delete(ConfigPath);
    }
}

sealed class FakeSensors : ISensors
{
    /// <summary>
    /// The must-have Stats of examples/reports/valid.json, under the real PC's
    /// identifiers (#18), among sensors that are easily mistaken for them.
    /// </summary>
    public Dictionary<string, float?> Readings { get; set; } = new()
    {
        ["/amdcpu/0/temperature/2"] = 71.6f,
        ["/amdcpu/0/temperature/3"] = 1,
        ["/amdcpu/0/load/0"] = 41.2f,
        ["/amdcpu/0/load/1"] = 2,
        ["/gpu-amd/0/temperature/0"] = 3,
        ["/gpu-amd/0/load/0"] = 4,
        ["/gpu-nvidia/0/temperature/0"] = 66.3f,
        ["/gpu-nvidia/0/temperature/2"] = 78.1f,
        ["/gpu-nvidia/0/load/0"] = 97,
        ["/gpu-nvidia/0/load/1"] = 5,
        ["/vram/data/2"] = 6,
        ["/ram/data/0"] = 23.4f,
        ["/ram/data/1"] = 7,
    };

    public Exception? Failure { get; set; }

    public int Opens { get; private set; }
    public int Reads { get; private set; }
    public int Closes { get; private set; }

    public ISensors Open()
    {
        Opens++;
        return this;
    }

    public IReadOnlyDictionary<string, float?> Read()
    {
        Reads++;
        return Failure is null ? Readings : throw Failure;
    }

    public void Dispose() => Closes++;
}

sealed class FakeLog : ILogger
{
    readonly ConcurrentQueue<string> _warnings = new();

    public IReadOnlyList<string> Warnings => [.. _warnings];

    public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
        Func<TState, Exception?, string> formatter)
    {
        if (logLevel >= LogLevel.Warning)
            _warnings.Enqueue(formatter(state, exception));
    }

    public bool IsEnabled(LogLevel logLevel) => true;

    public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
}
