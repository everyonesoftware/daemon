using Daemon.Core;
using Xunit;

namespace Daemon.Core.Tests;

public sealed class SettingsSearchTests
{
    private static readonly SettingSearchEntry[] Entries =
    [
        new("key", "Brave Search API key", "Saved", "Web research"),
        new("timezone", "IANA timezone", "America/Los_Angeles", "Web research"),
        new("theme", "Theme", "Red fox", "Appearance"),
        new("current", "Current version", "0.1.240", "Updates"),
        new("about", "About allowance", "", "ChatGPT connection"),
        new("history", "View usage history", "", "ChatGPT connection"),
        new("search-history", "View search usage history", "", "Web research"),
        new("web", "Web research", "", "")
    ];

    [Theory]
    [InlineData("brvae", "key", 0, 5)]
    [InlineData("timezne", "timezone", 5, 8)]
    [InlineData("llow", "about", 7, 4)]
    [InlineData("TiMe", "timezone", 5, 4)]
    public void HighlightsPartialOrCorrectedName(string query, string id, int start, int length)
    {
        var result = SettingsSearch.Find(Entries, query)[0];
        Assert.Equal(id, result.Entry.Id);
        Assert.Contains(new SettingSearchSpan(start, length), result.Name);
    }

    [Fact]
    public void MatchesValueWordsAndBreadcrumbAcrossFields()
    {
        var result = Assert.Single(SettingsSearch.Find(Entries, "web timezne angeles"));
        Assert.Equal("timezone", result.Entry.Id);
        Assert.Equal(new SettingSearchSpan(12, 7), Assert.Single(result.Value));
        Assert.Equal(new SettingSearchSpan(0, 3), Assert.Single(result.Section));
    }

    [Fact]
    public void PrioritizesExactNameAndKeepsSimilarNamesReachable()
    {
        Assert.Equal(new[] { "history", "search-history" }, SettingsSearch.Find(Entries, "view usage history").Select(x => x.Entry.Id));
        Assert.Equal("web", SettingsSearch.Find(Entries, "web research")[0].Entry.Id);
    }

    [Theory]
    [InlineData("red fox", "theme")]
    [InlineData("0.1.240", "current")]
    public void FindsRealDisplayValues(string query, string id) => Assert.Equal(id, Assert.Single(SettingsSearch.Find(Entries, query)).Entry.Id);

    [Fact]
    public void DoesNotAutocorrectNumericSettings()
    {
        SettingSearchEntry[] entries = [new("max", "Maximum requests", "1000", "Web research")];
        Assert.Empty(SettingsSearch.Find(entries, "maximum 100o"));
        Assert.Single(SettingsSearch.Find(entries, "maximum 1000"));
    }

    [Theory]
    [InlineData("")]
    [InlineData("  ")]
    [InlineData("…")]
    [InlineData("unrelated")]
    [InlineData("brvae nonexistent")]
    public void DoesNotReturnUnmatchedEntries(string query) => Assert.Empty(SettingsSearch.Find(Entries, query));
}
