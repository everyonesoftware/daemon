using System.Text.Json.Nodes;

namespace Daemon.Core;

/// <summary>Presentation rules for the server's Claude connection status.</summary>
public static class ClaudeConnection
{
    public static bool IsPending(JsonNode? status) =>
        status.Text("state") is "preparing" or "awaiting_code" or "verifying";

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
