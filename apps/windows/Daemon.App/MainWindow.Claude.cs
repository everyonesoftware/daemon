using System.Text.Json.Nodes;
using Daemon.Core;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;

namespace Daemon.App;

public sealed partial class MainWindow
{
    private JsonNode? claude;
    private bool claudeWatching;

    private void WireClaude()
    {
        Hook("RefreshClaude", async () => { await RefreshClaudeAsync(); await RefreshModelsAsync(); });
        Hook("ClaudeSignIn", () => ChangeClaudeAsync("signin", new { }));
        Hook("ClaudeCancel", () => ChangeClaudeAsync("cancel", new { }));
        Hook("ClaudeConnect", SubmitClaudeCodeAsync);
        Hook("ClaudeDisconnect", DisconnectClaudeAsync);
        Hook("ClaudeHistory", () => ShowUsageHistoryAsync(false, fromClaude: true));
        Hook("ClaudeOpenPage", async () =>
        {
            if (claude is null) return;
            await Windows.System.Launcher.LaunchUriAsync(
                ClaudeConnection.LoginUri(claude.Text("login_url")));
        });
        C<ToggleSwitch>("ClaudeActive").Toggled += async (_, _) =>
        {
            if (rendering || busy) return;
            bool active = C<ToggleSwitch>("ClaudeActive").IsOn;
            await GuardAsync(async () =>
            {
                // A rejected change must not leave the switch showing it.
                try { await ChangeClaudeAsync("active", new { active }); }
                finally { RenderClaude(); }
            });
        };
    }

    private async Task RefreshClaudeAsync(CancellationToken? cancellation = null)
    {
        var c = Need(); long epoch = accountEpoch;
        try
        {
            var result = await c.GetAsync("/api/claude/status", cancellation ?? accountLifetime.Token);
            cancellation?.ThrowIfCancellationRequested();
            if (!IsCurrentSession(c, epoch)) return;
            claude = result;
        }
        // Older servers have no Claude routes, so this is not a Settings error.
        catch (AgentException e) when (e is not SessionExpiredException)
        {
            if (!IsCurrentSession(c, epoch)) return;
            claude = null;
        }
        RenderClaude();
        WatchClaude();
    }

    private async Task ChangeClaudeAsync(string action, object body)
    {
        var c = Need(); long epoch = accountEpoch; var before = claude;
        var next = await c.PostAsync("/api/claude/" + action, body, accountLifetime.Token);
        if (!IsCurrentSession(c, epoch)) return;
        claude = next;
        RenderClaude();
        // Switching providers changes which models the composer may offer.
        if (before.Flag("active") != next.Flag("active")
            || before.Flag("connected") != next.Flag("connected")) await RefreshModelsAsync();
        WatchClaude();
    }

    /// <summary>Follows a sign-in while the server gets Claude Code or waits for the code.</summary>
    private async void WatchClaude()
    {
        if (claudeWatching || !ClaudeConnection.IsPending(claude) || client is null) return;
        claudeWatching = true;
        var c = client; long epoch = accountEpoch;
        try
        {
            while (IsCurrentSession(c, epoch) && settingsOpen && ClaudeConnection.IsPending(claude))
            {
                await Task.Delay(2000, accountLifetime.Token);
                if (!IsCurrentSession(c, epoch) || busy) continue;
                var before = claude;
                try
                {
                    var next = await c.GetAsync("/api/claude/status", accountLifetime.Token);
                    // An action that started meanwhile owns the newer answer.
                    if (!IsCurrentSession(c, epoch) || busy || claude != before) continue;
                    claude = next;
                    RenderClaude();
                    if (!ClaudeConnection.IsPending(next) && next.Flag("connected"))
                        await RefreshModelsAsync();
                }
                catch (AgentException e) when (e is not SessionExpiredException)
                {
                    Notify("Could not check the Claude sign-in. Retrying.", false);
                }
            }
        }
        catch (OperationCanceledException) { }
        catch (SessionExpiredException) { }
        catch (HttpRequestException)
        {
            if (IsCurrentSession(c, epoch))
                Notify("Could not check the Claude sign-in. Use refresh to retry.", false);
        }
        finally
        {
            claudeWatching = false;
            // A new account may have started a sign-in while this watcher was ending.
            if (!closed && epoch != accountEpoch) WatchClaude();
        }
    }

    private async Task SubmitClaudeCodeAsync()
    {
        var box = C<PasswordBox>("ClaudeCode");
        string code = box.Password.Trim();
        if (code.Length == 0) return;
        box.Password = "";
        await ChangeClaudeAsync("code", new { attempt_id = claude.Text("attempt_id"), code });
    }

    private async Task DisconnectClaudeAsync()
    {
        var c = Need(); long epoch = accountEpoch;
        var password = new PasswordBox { Header = "Daemon password" };
        var panel = new StackPanel { Spacing = 12 };
        panel.Children.Add(Text("Enter your Daemon password to confirm. Saved conversations are kept."));
        panel.Children.Add(password);
        try
        {
            if (await AskAsync("Disconnect Claude?", panel, "Disconnect") != ContentDialogResult.Primary
                || !IsCurrentSession(c, epoch)) return;
            string fresh = password.Password; password.Password = "";
            await ChangeClaudeAsync("disconnect", new { password = fresh });
        }
        finally { password.Password = ""; }
    }

    private void ResetClaude()
    {
        claude = null;
        C<PasswordBox>("ClaudeCode").Password = "";
        RenderClaude();
    }

    private void RenderClaude()
    {
        bool connected = claude.Flag("connected"), active = claude.Flag("active");
        bool supported = claude.Flag("supported"), pending = ClaudeConnection.IsPending(claude);
        string phase = claude.Text("state");
        C<TextBlock>("ClaudeBadge").Text = ClaudeConnection.StatusLabel(claude) + "  ↻";
        AutomationProperties.SetName(C<Button>("RefreshClaude"),
            "Refresh Claude connection status: " + ClaudeConnection.StatusLabel(claude));
        var download = ClaudeConnection.DownloadProgress(claude);
        string plan = claude.Text("plan");
        SetSettingsText("ClaudeAccount", string.Join(" · ", new[]
            { claude.Text("email"), plan == "" ? "" : plan + " plan" }.Where(part => part != "")));
        SetSettingsText("ClaudeError", claude.Text("error"));
        SetSettingsText("ClaudeMessage",
            claude is null ? "The Claude status could not be read. An older Daemon server does not offer it."
            : !supported ? "The Claude connection requires the Linux Daemon server."
            : download is not null ? "Downloading Claude Code to your server"
            : phase == "preparing" ? "Getting Claude Code ready. The first time, the server downloads about 320 MB."
            : phase == "verifying" ? "Checking the code…"
            : phase == "awaiting_code" ? "Open Claude’s sign-in page, approve access, then paste the code it shows you. Daemon passes the code to Claude Code on your server and does not keep it."
            : connected ? "" : "Use your own Claude subscription in Daemon.");
        static Visibility Show(bool show) => show ? Visibility.Visible : Visibility.Collapsed;
        C<StackPanel>("ClaudeDownload").Visibility = Show(download is not null);
        if (download is not null)
        {
            C<ProgressBar>("ClaudeDownloadBar").Value = download.Percent;
            C<TextBlock>("ClaudeDownloadRate").Text = download.Figures;
            C<TextBlock>("ClaudeDownloadLeft").Text = download.Left;
        }
        C<Button>("ClaudeSignIn").Visibility = Show(supported && !connected && !pending && phase != "unavailable");
        C<StackPanel>("ClaudePending").Visibility = Show(phase == "awaiting_code");
        C<Button>("ClaudeCancel").Visibility = Show(pending);
        C<ToggleSwitch>("ClaudeActive").Visibility = Show(!pending && (connected || active));
        C<Button>("ClaudeDisconnect").Visibility = Show(!pending && connected);
        C<StackPanel>("ClaudeUsage").Visibility = Show(connected);
        if (phase != "awaiting_code") C<PasswordBox>("ClaudeCode").Password = "";
        bool wasRendering = rendering;
        rendering = true;
        try { C<ToggleSwitch>("ClaudeActive").IsOn = active; }
        finally { rendering = wasRendering; }
        static string Local(long seconds) =>
            DateTimeOffset.FromUnixTimeSeconds(seconds).ToLocalTime().ToString("g");
        var usage = claude?["usage"];
        C<TextBlock>("ClaudeFiveHour").Text =
            ClaudeConnection.WindowText("Five-hour window", usage?["five_hour"], Local);
        C<TextBlock>("ClaudeWeekly").Text =
            ClaudeConnection.WindowText("Weekly window", usage?["seven_day"], Local);
        long checkedAt = usage?["checked_at"]?.GetValue<long>() ?? 0;
        C<TextBlock>("ClaudeChecked").Text = checkedAt > 0
            ? "Checked " + Local(checkedAt) + "."
            : "Not checked yet.";
        SetClaudeActions();
        RenderSettingsSearch();
    }

    private void SetClaudeActions()
    {
        foreach (string name in new[]
            { "RefreshClaude", "ClaudeSignIn", "ClaudeCancel", "ClaudeConnect", "ClaudeDisconnect",
              "ClaudeHistory" })
            C<Button>(name).IsEnabled = !busy;
        C<ToggleSwitch>("ClaudeActive").IsEnabled = !busy;
    }
}
