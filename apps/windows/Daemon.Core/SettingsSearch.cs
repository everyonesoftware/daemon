using System.Text.RegularExpressions;

namespace Daemon.Core;

public sealed record SettingSearchEntry(string Id, string Name, string Value, string Section);
public readonly record struct SettingSearchSpan(int Start, int Length);
public sealed record SettingSearchResult(SettingSearchEntry Entry, IReadOnlyList<SettingSearchSpan> Name,
    IReadOnlyList<SettingSearchSpan> Value, IReadOnlyList<SettingSearchSpan> Section);

public static class SettingsSearch
{
    private static readonly Regex Words = new(@"[\p{L}\p{M}\p{N}]+", RegexOptions.CultureInvariant);

    public static IReadOnlyList<SettingSearchResult> Find(IEnumerable<SettingSearchEntry> entries, string query)
    {
        string[] tokens = Words.Matches(query).Select(m => m.Value).Distinct(StringComparer.OrdinalIgnoreCase).ToArray();
        if (tokens.Length == 0) return [];

        var results = new List<(int Score, SettingSearchResult Result)>();
        foreach (var entry in entries)
        {
            string[] fields = [entry.Name, entry.Value, entry.Section];
            var words = fields.Select(field => Words.Matches(field)).ToArray();
            List<SettingSearchSpan>[] spans = [[], [], []];
            int score = 0;
            foreach (var token in tokens)
            {
                int best = 0;
                var hits = new List<(int Field, int Score, SettingSearchSpan Span)>();
                for (int field = 0; field < fields.Length; field++)
                {
                    foreach (Match word in words[field])
                    {
                        if (MatchWord(token, word) is not { } hit) continue;
                        hits.Add((field, hit.Score, hit.Span));
                        best = Math.Max(best, hit.Score + 2 - field);
                    }
                }
                if (best == 0) { score = 0; break; }
                score += best;
                int strongest = hits.Max(hit => hit.Score);
                foreach (var hit in hits)
                    if (hit.Score == strongest || (strongest >= 8 && hit.Score >= 8)) spans[hit.Field].Add(hit.Span);
            }
            if (score == 0) continue;
            if (entry.Name.Equals(query.Trim(), StringComparison.OrdinalIgnoreCase)) score += 7;
            else if (entry.Value.Equals(query.Trim(), StringComparison.OrdinalIgnoreCase)) score += 5;
            results.Add((score, new(entry, Merge(spans[0]), Merge(spans[1]), Merge(spans[2]))));
        }
        return results.OrderByDescending(x => x.Score).Select(x => x.Result).ToArray();
    }

    private static (int Score, SettingSearchSpan Span)? MatchWord(string token, Match word)
    {
        int position = word.Value.IndexOf(token, StringComparison.OrdinalIgnoreCase);
        if (position >= 0)
            return (word.Length == token.Length ? 12 : position == 0 ? 10 : 8,
                new(word.Index + position, token.Length));
        if (token.Length < 4 || token.Any(char.IsNumber) || word.Value.Any(char.IsNumber)) return null;

        int limit = token.Length >= 8 ? 2 : 1;
        if (Math.Abs(token.Length - word.Length) <= limit)
        {
            int edits = EditDistance(token.ToUpperInvariant(), word.Value.ToUpperInvariant());
            if (edits <= limit) return (6 - edits, new(word.Index, word.Length));
        }
        return null;
    }

    // Optimal string alignment: an adjacent transposition costs one edit.
    private static int EditDistance(string left, string right)
    {
        int[,] cost = new int[left.Length + 1, right.Length + 1];
        for (int i = 0; i <= left.Length; i++) cost[i, 0] = i;
        for (int j = 0; j <= right.Length; j++) cost[0, j] = j;
        for (int i = 1; i <= left.Length; i++)
        for (int j = 1; j <= right.Length; j++)
        {
            cost[i, j] = Math.Min(Math.Min(cost[i - 1, j], cost[i, j - 1]) + 1,
                cost[i - 1, j - 1] + (left[i - 1] == right[j - 1] ? 0 : 1));
            if (i > 1 && j > 1 && left[i - 1] == right[j - 2] && left[i - 2] == right[j - 1])
                cost[i, j] = Math.Min(cost[i, j], cost[i - 2, j - 2] + 1);
        }
        return cost[left.Length, right.Length];
    }

    private static IReadOnlyList<SettingSearchSpan> Merge(List<SettingSearchSpan> spans)
    {
        var merged = new List<SettingSearchSpan>();
        foreach (var span in spans.OrderBy(x => x.Start))
        {
            if (merged.Count > 0 && merged[^1] is var previous && span.Start <= previous.Start + previous.Length)
                merged[^1] = new(previous.Start, Math.Max(previous.Start + previous.Length, span.Start + span.Length) - previous.Start);
            else merged.Add(span);
        }
        return merged;
    }
}
