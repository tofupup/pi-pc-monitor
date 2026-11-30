using System.Net;

namespace PcMonitor.Tests;

public sealed class ConfigTests : IDisposable
{
    readonly Harness _h = new();

    public void Dispose() => _h.Dispose();

    [Theory]
    [InlineData("127.0.0.1")]
    [InlineData("localhost")]
    public void ReportsGoToTheConfiguredHostAndPortWithTheToken(string hostname)
    {
        Assert.Equal(Harness.Token, _h.Start(hostname: hostname).Receive()["token"]!.GetValue<string>());
    }

    [Fact]
    public void ThePortIsOptionalAndUnknownSettingsAreIgnored()
    {
        using var h = new Harness(new IPEndPoint(IPAddress.Loopback, 47800));
        h.StartWithConfig("hostname = \"127.0.0.1\"\ntoken = \"t\"\ncolour = \"red\"\n[future]\nx = 1\n").Receive();
    }

    [Theory]
    [InlineData("token = \"t\"", "hostname")]
    [InlineData("hostname = \"\"\ntoken = \"t\"", "hostname")]
    [InlineData("hostname = \"h\"", "token")]
    [InlineData("hostname = \"h\"\ntoken = 5", "token")]
    [InlineData("hostname = \"h\"\ntoken = \"t\"\nport = 0", "port")]
    [InlineData("hostname = \"h\"\ntoken = \"t\"\nport = 65536", "port")]
    [InlineData("hostname = \"h\"\ntoken = \"t\"\nport = \"47800\"", "port")]
    public void ABadSettingIsNamed(string config, string setting)
    {
        var e = Assert.Throws<ConfigException>(() => _h.StartWithConfig(config));
        Assert.Contains(setting, e.Message);
    }

    [Fact]
    public void AFileThatIsMissingOrNotTomlIsNamed()
    {
        Assert.Contains("no-such.toml", Assert.Throws<ConfigException>(() => _h.StartWithConfigFile("no-such.toml")).Message);
        Assert.Throws<ConfigException>(() => _h.StartWithConfig("hostname = = \"h\""));
    }

    [Fact]
    public void AHostThatIsNotFoundDoesNotStopTheReporter()
    {
        _h.Start(hostname: "no-such-host.invalid");
        _h.Clock.Advance(TimeSpan.FromSeconds(1));

        Assert.Contains("no-such-host.invalid", Assert.Single(_h.Log.Warnings));
    }
}
