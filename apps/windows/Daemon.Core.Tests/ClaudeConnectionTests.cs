using System.Text.Json.Nodes;
using Daemon.Core;
using Xunit;

namespace Daemon.Core.Tests;

public sealed class ClaudeConnectionTests
{
    [Theory]
    [InlineData("""{"supported":false}""", "Unavailable on this server")]
    [InlineData("""{"supported":true,"state":"disconnected"}""", "Not connected")]
    [InlineData("""{"supported":true,"state":"awaiting_code"}""", "Signing in")]
    [InlineData("""{"supported":true,"state":"disconnected","active":true}""", "Sign-in required")]
    [InlineData("""{"supported":true,"connected":true,"active":true}""",
        "Connected · used for new messages")]
    public void StatusLabelFollowsServerState(string json, string expected) =>
        Assert.Equal(expected, ClaudeConnection.StatusLabel(JsonNode.Parse(json)));

    [Fact]
    public void MissingWindowsAreUnknownRatherThanZero()
    {
        Assert.Equal("Weekly window: unknown",
            ClaudeConnection.WindowText("Weekly window", null, _ => "later"));
        Assert.Equal("Weekly window: 0% used · resets later", ClaudeConnection.WindowText(
            "Weekly window", JsonNode.Parse("""{"used_percent":0,"resets_at":9}"""), _ => "later"));
    }

    [Theory]
    [InlineData("http://claude.ai/oauth")]
    [InlineData("https://claude.ai.example.com/oauth")]
    [InlineData("https://user@claude.ai/oauth")]
    [InlineData("https://claude.ai:444/oauth")]
    public void LoginPageMustBeAnthropicHttps(string url) =>
        Assert.Throws<AgentException>(() => ClaudeConnection.LoginUri(url));

    [Fact]
    public void DownloadProgressShowsSpeedAndTimeLeft()
    {
        var status = JsonNode.Parse("""
            {"supported":true,"state":"preparing","download":{"received_bytes":141000000,
            "total_bytes":320000000,"bytes_per_second":12000000,"seconds_left":15}}
            """);
        Assert.Equal(new ClaudeConnection.Download(44, "44% · 12 MB/s", "About 15 seconds left"),
            ClaudeConnection.DownloadProgress(status));
        Assert.Equal("Downloading", ClaudeConnection.StatusLabel(status));
        Assert.Null(ClaudeConnection.DownloadProgress(
            JsonNode.Parse("""{"state":"preparing"}""")));
    }
}
