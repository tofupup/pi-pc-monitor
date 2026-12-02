using System.Reflection;
using Microsoft.Extensions.Logging;
using PcMonitor;

var configPath = Config.DefaultPath;
switch (args)
{
    case []:
        break;
    case ["--config", var path]:
        configPath = path;
        break;
    default:
        Console.Error.WriteLine("usage: pcmon-reporter [--config <path>]");
        return 2;
}

using var logs = LoggerFactory.Create(b => b.AddSimpleConsole(o => o.SingleLine = true));
var log = logs.CreateLogger("Reporter");
try
{
    using var reporter = Reporter.Start(new ReporterOptions
    {
        ConfigPath = configPath,
        Version = Assembly.GetExecutingAssembly().GetCustomAttribute<AssemblyInformationalVersionAttribute>()!.InformationalVersion,
        OpenSensors = () => new LibreHardwareMonitorSensors(log),
        OpenKraken = HidSharpDevice.OpenKraken,
        Clock = TimeProvider.System,
        Log = log,
    });
    log.LogInformation("Sending a Report every second. Press Ctrl+C to stop.");

    using var stop = new ManualResetEventSlim();
    Console.CancelKeyPress += (_, e) =>
    {
        e.Cancel = true;
        stop.Set();
    };
    stop.Wait();
    return 0;
}
catch (ConfigException e)
{
    log.LogError("{Error}", e.Message);
    return 1;
}
