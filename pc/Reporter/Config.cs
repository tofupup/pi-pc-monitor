using Tomlyn;
using Tomlyn.Model;

namespace PcMonitor;

/// <summary>A config that can't be used. The message names the file and the setting.</summary>
public sealed class ConfigException(string message) : Exception(message);

sealed record Config(string Hostname, string Token, int Port)
{
    const int DefaultPort = 47800;

    public static string DefaultPath => Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.CommonApplicationData), "PC Monitor", "reporter.toml");

    public static Config Load(string path)
    {
        TomlTable table;
        try
        {
            table = TomlSerializer.Deserialize<TomlTable>(File.ReadAllText(path)) ?? [];
        }
        catch (Exception e) when (e is IOException or UnauthorizedAccessException or TomlException)
        {
            throw new ConfigException($"config {path}: {e.Message}");
        }

        string Required(string key) =>
            table.TryGetValue(key, out var v) && v is string { Length: > 0 } s
                ? s
                : throw new ConfigException($"config {path}: {key} is missing or not text");

        var port = DefaultPort;
        if (table.TryGetValue("port", out var p))
            port = p is long and >= 1 and <= 65535
                ? (int)(long)p
                : throw new ConfigException($"config {path}: port must be 1 to 65535");
        return new Config(Required("hostname"), Required("token"), port);
    }
}
