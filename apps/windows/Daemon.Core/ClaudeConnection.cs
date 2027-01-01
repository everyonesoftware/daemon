using System.Text.Json.Nodes;

namespace Daemon.Core;

/// <summary>Presentation rules for the server's Claude connection status.</summary>
public static class ClaudeConnection
{
    public static bool IsPending(JsonNode? status) =>
        status.Text("state") is "preparing" or "awaiting_code" or "verifying";

    public sealed record Download(int Percent, string Figures, string Left);

    /// <summary>The server reports a download only while a sign-in waits for Claude Code.</summary>
    public static Download? DownloadProgress(JsonNode? status)
    {
        if (status.Text("state") != "preparing" || status?["download"] is not JsonNode download)
            return null;
        static double Number(JsonNode node, string key) =>
            node[key] is JsonValue value && value.TryGetValue(out double number) ? number : 0;
        double total = Number(download, "total_bytes");
        if (total <= 0) return null;
        int percent = (int)(Math.Clamp(Number(download, "received_bytes"), 0, total) * 100 / total);
        double speed = Number(download, "bytes_per_second") / 1e6;
        string rate = speed <= 0 ? ""
            : " · " + speed.ToString(speed < 10 ? "0.0" : "0") + " MB/s";
        long seconds = (long)Number(download, "seconds_left");
        long minutes = (long)Math.Round(seconds / 60.0);
        string left = percent >= 100 ? "Verifying the download…"
            : seconds <= 0 ? "Estimating time left…"
            : seconds == 1 ? "About 1 second left"
            : seconds < 60 ? $"About {seconds} seconds left"
            : minutes == 1 ? "About 1 minute left"
            : $"About {minutes} minutes left";
        return new(percent, percent + "%" + rate, left);
    }

    public static Uri LoginUri(string value)
    {
        if (!Uri.TryCreate(value, UriKind.Absolute, out var uri) || uri.Scheme != "https"
            || !string.IsNullOrEmpty(uri.UserInfo) || uri.Port != 443
            || uri.Host is not ("claude.ai" or "claude.com" or "platform.claude.com"))
            throw new AgentException("The server returned an untrusted Claude sign-in page.");
        return uri;
    }

    public static string StatusLabel(JsonNode? status)
    {
        if (status is null) return "Unavailable";
        if (!status.Flag("supported")) return "Unavailable on this server";
        if (status.Flag("connected"))
            return status.Flag("active") ? "Connected · used for new messages" : "Connected";
        if (DownloadProgress(status) is not null) return "Downloading";
        if (IsPending(status)) return "Signing in";
        if (status.Flag("active")) return "Sign-in required";
        return status.Text("state") == "unavailable" ? "Unavailable" : "Not connected";
    }

    /// <summary>A missing or reset window is unknown, never zero.</summary>
    public static string WindowText(string name, JsonNode? window, Func<long, string> localTime)
    {
        if (window?["used_percent"] is not JsonValue value || !value.TryGetValue(out double used)
            || used is < 0 or > 100) return name + ": unknown";
        long resets = window["resets_at"] is JsonValue at && at.TryGetValue(out long seconds) ? seconds : 0;
        return $"{name}: {used:0}% used" + (resets > 0 ? " · resets " + localTime(resets) : "");
    }
}
