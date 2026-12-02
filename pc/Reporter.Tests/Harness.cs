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
    public FakeKraken Kraken { get; }
    public FakeClock Clock { get; } = new(new DateTimeOffset(2026, 11, 30, 13, 5, 7, 123, TimeSpan.Zero));
    public FakeLog Log { get; } = new();

    public Harness()
    {
        Kraken = new FakeKraken(Clock);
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
            OpenKraken = Kraken.Open,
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

    /// <summary>Thrown when it's closed.</summary>
    public Exception? CloseFailure { get; set; }

    /// <summary>Called at the start of each read.</summary>
    public Action? OnRead { get; set; }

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
        OnRead?.Invoke();
        return Failure is null ? Readings : throw Failure;
    }

    public void Dispose()
    {
        Closes++;
        if (CloseFailure is not null)
            throw CloseFailure;
    }
}

/// <summary>
/// A fake clock whose timers, like real ones, don't hold each other up, and come
/// due at each period however long a callback takes. Advancing it still returns
/// only once every callback that came due has ended, except one that's hung, so a
/// passing test never waits.
/// </summary>
sealed class FakeClock(DateTimeOffset start) : FakeTimeProvider(start)
{
    readonly AsyncLocal<TaskCompletionSource?> _callback = new();

    public override ITimer CreateTimer(TimerCallback callback, object? state, TimeSpan dueTime, TimeSpan period)
    {
        var due = GetUtcNow() + dueTime;
        ITimer? timer = null;
        // FakeTimeProvider counts a period from the end of the callback, so each is armed here instead.
        timer = base.CreateTimer(_ =>
        {
            while (due <= GetUtcNow())
                due += period;
            timer!.Change(due - GetUtcNow(), Timeout.InfiniteTimeSpan);
            Run(() => callback(state));
        }, null, Timeout.InfiniteTimeSpan, Timeout.InfiniteTimeSpan);
        timer.Change(dueTime, Timeout.InfiniteTimeSpan);
        return timer;
    }

    void Run(Action callback)
    {
        var endedOrHung = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        _ = Task.Run(() =>
        {
            _callback.Value = endedOrHung;
            try
            {
                callback();
                endedOrHung.TrySetResult();
            }
            catch (Exception e)
            {
                endedOrHung.TrySetException(e);
            }
        });
        endedOrHung.Task.GetAwaiter().GetResult();
    }

    /// <summary>Hangs the timer callback that calls it, until released.</summary>
    public void Hang(ManualResetEventSlim released)
    {
        _callback.Value!.TrySetResult();
        released.Wait();
    }
}

/// <summary>
/// The Kraken's HID device. Input reports are queued at a time on the fake clock,
/// and waiting for one moves the clock to it. Waiting for none returns at once
/// without moving the clock, so a turn that listens takes no time unless a test
/// says so.
/// </summary>
sealed class FakeKraken(FakeClock clock)
{
    readonly List<(DateTimeOffset At, byte[] Report)> _queue = [];
    DateTimeOffset _nextSecond = clock.Start;

    /// <summary>
    /// The status report it sends by itself at each whole second, or null for none.
    /// One whose second has passed unread is dropped.
    /// </summary>
    public byte[]? EverySecond { get; set; } = Status(34.8, 2688, 970);

    /// <summary>Whether it's plugged in. Unplugging it breaks open handles for good.</summary>
    public bool Connected
    {
        get => _connected;
        set
        {
            _connected = value;
            if (!value)
                _plug++;
        }
    }
    bool _connected = true;
    int _plug;

    /// <summary>Reports that never stop, 1 ms apart.</summary>
    public bool Flooded { get; set; }

    public Exception? OpenFailure { get; set; }

    /// <summary>Called at the start of each read.</summary>
    public Action? OnRead { get; set; }

    public int OpenAttempts { get; private set; }
    public int Closes { get; private set; }
    public int Reads { get; private set; }

    /// <summary>
    /// A status report as the Kraken sends it, with other values' bytes filled in:
    /// <c>75 02</c>, sent unasked, or <c>75 01</c>, a reply to whoever asked.
    /// </summary>
    public static byte[] Status(double liquid, int pump, int fan, byte kind = 0x02)
    {
        var report = new byte[64];
        Array.Fill(report, (byte)0x5A);
        (report[0], report[1]) = (0x75, kind);
        var tenths = (int)Math.Round(liquid * 10);
        (report[15], report[16]) = ((byte)(tenths / 10), (byte)(tenths % 10));
        (report[17], report[18]) = ((byte)pump, (byte)(pump >> 8));
        (report[23], report[24]) = ((byte)fan, (byte)(fan >> 8));
        return report;
    }

    /// <summary>Queues a report, as when FanControl asks for one.</summary>
    public void Queue(byte[] report, TimeSpan delay = default)
    {
        Insert(clock.GetUtcNow() + delay, report);
    }

    public IHidDevice? Open()
    {
        OpenAttempts++;
        if (OpenFailure is not null)
            throw OpenFailure;
        return Connected ? new Handle(this, _plug) : null;
    }

    sealed class Handle(FakeKraken kraken, int plug) : IHidDevice
    {
        public byte[]? Read(TimeSpan timeout)
        {
            kraken.Reads++;
            kraken.OnRead?.Invoke();
            ThrowIfGone();
            if (kraken.Flooded)
            {
                kraken.Advance(TimeSpan.FromMilliseconds(1));
                return Status(1, 2, 3);
            }
            kraken.QueueSeconds(kraken.Now + timeout);
            if (kraken._queue is [var next, ..] && next.At <= kraken.Now + timeout)
            {
                if (next.At > kraken.Now)
                    kraken.Advance(next.At - kraken.Now);
                kraken._queue.RemoveAt(0);
                return next.Report;
            }
            return null;
        }

        void ThrowIfGone()
        {
            if (plug != kraken._plug)
                throw new IOException("device gone");
        }

        public void Dispose() => kraken.Closes++;
    }

    DateTimeOffset Now => clock.GetUtcNow();

    void Advance(TimeSpan by) => clock.Advance(by);

    /// <summary>In time order, after any queued for the same time.</summary>
    void Insert(DateTimeOffset at, byte[] report)
    {
        var i = _queue.FindIndex(q => q.At > at);
        _queue.Insert(i < 0 ? _queue.Count : i, (at, report));
    }

    void QueueSeconds(DateTimeOffset until)
    {
        for (; _nextSecond <= until; _nextSecond += TimeSpan.FromSeconds(1))
            if (EverySecond is { } report && _nextSecond >= Now)
            {
                Insert(_nextSecond, report);
            }
    }
}

sealed class FakeLog : ILogger
{
    readonly ConcurrentQueue<string> _warnings = new(), _infos = new();

    public IReadOnlyList<string> Warnings => [.. _warnings];
    public IReadOnlyList<string> Infos => [.. _infos];

    public void Log<TState>(LogLevel logLevel, EventId eventId, TState state, Exception? exception,
        Func<TState, Exception?, string> formatter)
    {
        if (logLevel >= LogLevel.Warning)
            _warnings.Enqueue(formatter(state, exception));
        else if (logLevel == LogLevel.Information)
            _infos.Enqueue(formatter(state, exception));
    }

    public bool IsEnabled(LogLevel logLevel) => true;

    public IDisposable? BeginScope<TState>(TState state) where TState : notnull => null;
}
