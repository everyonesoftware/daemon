using System.Text.Json.Nodes;
using Daemon.Core;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Controls.Primitives;
using Microsoft.UI.Xaml.Input;

namespace Daemon.App;

public sealed partial class MainWindow
{
    private Action? dismissUsageHistory;

    private async Task ShowUsageHistoryAsync(bool research, bool fromClaude = false)
    {
        // Claude history is account-wide and needs no ChatGPT profile.
        bool chatgpt = !research && !fromClaude;
        var c = Need();
        long epoch = accountEpoch;
        string profile = activeProfile;
        if (chatgpt && profile == "") throw new AgentException("Select an active ChatGPT account first.");
        string title = fromClaude ? "Claude usage" : research ? "Brave Search usage" : "ChatGPT usage";

        (string Id, string Label)[] rangeOptions = [("24h", "24 hours"), ("week", "1 week"), ("period", "Entire period")];
        var selectedRange = rangeOptions[0];
        var rangeMenu = new MenuFlyout { Placement = FlyoutPlacementMode.BottomEdgeAlignedLeft };
        var range = new DropDownButton
        {
            Flyout = rangeMenu, Content = selectedRange.Label, MinHeight = 36,
            HorizontalAlignment = HorizontalAlignment.Left, VerticalAlignment = VerticalAlignment.Center
        };
        AutomationProperties.SetName(range, $"History range: {selectedRange.Label}");
        var close = new Button { Content = "×", FontSize = 18, MinHeight = 36, MinWidth = 36, Padding = new Thickness(0) };
        AutomationProperties.SetName(close, "Close usage history");
        var heading = UsageHistoryPlot.Label(title, 18, UsageHistoryPlot.Ink);
        heading.FontWeight = Microsoft.UI.Text.FontWeights.SemiBold;
        heading.VerticalAlignment = VerticalAlignment.Center;
        AutomationProperties.SetHeadingLevel(heading, AutomationHeadingLevel.Level1);
        var header = HistoryRow(heading, range, close);
        header.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        header.RowDefinitions.Add(new RowDefinition { Height = GridLength.Auto });
        var windows = new ComboBox { Header = "Allowance window", Visibility = Visibility.Collapsed, HorizontalAlignment = HorizontalAlignment.Stretch };
        var display = new StackPanel { Spacing = 12 };
        var body = new StackPanel { Spacing = 10, Padding = new Thickness(0, 0, 8, 0), Children = { windows, display } };
        var scroller = new ScrollViewer { Content = body, HorizontalScrollMode = ScrollMode.Disabled, HorizontalScrollBarVisibility = ScrollBarVisibility.Disabled };
        var content = new StackPanel { Spacing = 16, TabFocusNavigation = KeyboardNavigationMode.Cycle, Children = { header, scroller } };
        // Keep the history surface below the native drag region, rather than in a root-level modal popup.
        const double panelPadding = 24;
        var panel = new Border
        {
            Background = UsageHistoryPlot.Panel, BorderBrush = UsageHistoryPlot.Rule, BorderThickness = new Thickness(1),
            CornerRadius = new CornerRadius(10), Padding = new Thickness(panelPadding), MaxWidth = 944,
            HorizontalAlignment = HorizontalAlignment.Center, VerticalAlignment = VerticalAlignment.Center, Child = content
        };
        AutomationProperties.SetName(panel, title);
        void Resize()
        {
            panel.Width = Math.Clamp(root.ActualWidth - 56, 0, panel.MaxWidth);
            bool compact = panel.Width - 2 * (panelPadding + 1) < 390;
            Grid.SetRow(range, compact ? 1 : 0);
            Grid.SetColumn(range, compact ? 0 : 1);
            scroller.MaxHeight = Math.Clamp(root.ActualHeight - (compact ? 194 : 146), 0, 660);
        }
        Resize();
        SizeChangedEventHandler resize = (_, _) => Resize();
        var dismissed = new TaskCompletionSource(TaskCreationOptions.RunContinuationsAsynchronously);
        void Dismiss() => dismissed.TrySetResult();
        close.Click += (_, _) => Dismiss();
        content.KeyDown += (_, e) =>
        {
            if (e.Handled || e.Key != Windows.System.VirtualKey.Escape) return;
            e.Handled = true;
            if (rangeMenu.IsOpen) rangeMenu.Hide();
            else Dismiss();
        };

        using var lifetime = CancellationTokenSource.CreateLinkedTokenSource(accountLifetime.Token);
        CancellationTokenSource? pending = null;
        long revision = 0;
        bool filling = false, open = true;
        string selectedWindow = "";
        JsonNode? lastResult = null;
        var timer = DispatcherQueue.CreateTimer();
        timer.Interval = TimeSpan.FromMinutes(1);
        bool OwnsDialog() => open && !dismissed.Task.IsCompleted && IsCurrentSession(c, epoch) && (!chatgpt || activeProfile == profile);
        async Task Read(bool refresh = false)
        {
            if (!OwnsDialog()) return;
            long requestRevision = ++revision;
            pending?.Cancel();
            using var request = CancellationTokenSource.CreateLinkedTokenSource(lifetime.Token);
            pending = request;
            bool OwnsRead() => requestRevision == revision && OwnsDialog();
            if (!refresh)
            {
                lastResult = null;
                display.Children.Clear();
                display.Children.Add(UsageHistoryPlot.Label("Loading usage history…", 14));
            }
            string rangeId = selectedRange.Id;
            try
            {
                string query = "range=" + Wire.Segment(rangeId);
                if (chatgpt) query += "&profile_id=" + Wire.Segment(profile);
                if (!research && selectedWindow != "") query += "&window_id=" + Wire.Segment(selectedWindow);
                string route = research ? "/api/research/history?" : fromClaude ? "/api/claude/history?" : "/api/usage/history?";
                var result = await c.GetAsync(route + query, request.Token);
                if (!OwnsRead()) return;
                var model = UsageHistoryChart.Create(result, rangeId, DateTimeOffset.UtcNow.ToUnixTimeSeconds());
                if (!research)
                {
                    filling = true;
                    try
                    {
                        // Both windows together leave nothing to select.
                        bool stacked = result["five_hour"] is not null;
                        selectedWindow = stacked ? "" : result.Text("window_id");
                        var options = (stacked ? [] : result.Items("windows")).Select(item => (Id: item.Text("id"), Label: item.Text("label"))).ToArray();
                        if (!windows.Items.Cast<ComboBoxItem>().Select(item => ((string)item.Tag, (string)item.Content)).SequenceEqual(options))
                        {
                            windows.Items.Clear();
                            foreach (var option in options) windows.Items.Add(new ComboBoxItem { Content = option.Label, Tag = option.Id });
                        }
                        windows.SelectedIndex = Array.FindIndex(options, item => item.Id == selectedWindow);
                        windows.Visibility = windows.Items.Count > 1 ? Visibility.Visible : Visibility.Collapsed;
                    }
                    finally { filling = false; }
                }
                RenderHistory(display, model, result, rangeId);
                lastResult = result;
            }
            catch (OperationCanceledException) when (request.IsCancellationRequested) { }
            catch (SessionExpiredException) { if (OwnsRead()) ClearAccount(); }
            catch
            {
                if (OwnsRead())
                {
                    if (refresh && lastResult?.DeepClone() is JsonObject cached)
                    {
                        cached["stale"] = true;
                        if (cached["five_hour"] is JsonObject fiveHour) fiveHour["stale"] = true;
                        cached["warning"] = "Usage history could not be refreshed. Showing last-known observations.";
                        RenderHistory(display, UsageHistoryChart.Create(cached, rangeId, DateTimeOffset.UtcNow.ToUnixTimeSeconds()), cached, rangeId);
                    }
                    else
                    {
                        display.Children.Clear();
                        display.Children.Add(UsageHistoryPlot.Label("Usage history could not be loaded. Change range or reopen to retry.", 14, UsageHistoryPlot.Amber));
                    }
                }
            }
            finally { if (ReferenceEquals(pending, request)) pending = null; }
        }

        foreach (var option in rangeOptions)
        {
            var item = new RadioMenuFlyoutItem { Text = option.Label, IsChecked = option == selectedRange };
            item.Click += async (_, _) =>
            {
                if (!OwnsDialog() || option == selectedRange) return;
                selectedRange = option;
                range.Content = option.Label;
                AutomationProperties.SetName(range, $"History range: {option.Label}");
                await Read();
            };
            rangeMenu.Items.Add(item);
        }
        windows.SelectionChanged += async (_, _) =>
        {
            if (filling || !OwnsDialog() || windows.SelectedItem is not ComboBoxItem { Tag: string id }) return;
            selectedWindow = id;
            await Read();
        };
        timer.Tick += async (_, _) => { if (pending is null) await Read(refresh: true); };
        content.Loaded += (_, _) =>
        {
            if (OwnsDialog()) range.Focus(FocusState.Programmatic);
        };
        var overlay = C<Grid>("UsageHistoryOverlay");
        var shellContent = C<ContentControl>("ShellContent");
        var launcher = C<Button>(research ? "ResearchHistory" : fromClaude ? "ClaudeHistory" : "UsageHistory");
        dismissUsageHistory = Dismiss;
        root.SizeChanged += resize;
        try
        {
            overlay.Children.Add(panel);
            shellContent.IsEnabled = false;
            overlay.Visibility = Visibility.Visible;
            timer.Start();
            _ = Read();
            await dismissed.Task;
        }
        finally
        {
            open = false;
            if (rangeMenu.IsOpen) rangeMenu.Hide();
            timer.Stop();
            lifetime.Cancel();
            root.SizeChanged -= resize;
            overlay.Visibility = Visibility.Collapsed;
            overlay.Children.Remove(panel);
            shellContent.IsEnabled = true;
            dismissUsageHistory = null;
            if (IsCurrentSession(c, epoch)) launcher.Focus(FocusState.Programmatic);
        }
    }

    private static void RenderHistory(StackPanel display, UsageHistoryChart model, JsonNode result, string range)
    {
        var oldPlots = display.Children.OfType<UsageHistoryPlot>().ToArray();
        int focused = Array.FindIndex(oldPlots, plot => plot.FocusState != FocusState.Unfocused);
        var focusState = focused < 0 ? FocusState.Unfocused : oldPlots[focused].FocusState;
        display.Children.Clear();

        // Claude sends its five-hour window beside the weekly one, over the same range.
        var fiveHour = result["five_hour"];
        var session = fiveHour is null ? null : UsageHistoryChart.Create(fiveHour, range, model.Now);
        double? sharedEnd = session is null ? null : UsageHistoryPlot.EndAt(model, range);

        if (session is null) AddHistorySummary(display, model, range, sharedEnd, null);
        else
        {
            var weekly = new StackPanel { Spacing = 4 };
            var hourly = new StackPanel { Spacing = 4 };
            AddHistorySummary(weekly, model, range, sharedEnd, "Weekly");
            AddHistorySummary(hourly, session, range, sharedEnd, "5-hour");
            var summary = new Grid { ColumnSpacing = 24 };
            foreach (var (panel, column) in new[] { (weekly, 0), (hourly, 1) })
            {
                summary.ColumnDefinitions.Add(new ColumnDefinition { Width = new GridLength(1, GridUnitType.Star) });
                Grid.SetColumn(panel, column);
                summary.Children.Add(panel);
            }
            display.Children.Add(summary);
        }

        string warning = result.Text("warning");
        if (warning == "" && model.Outdated)
            warning = model.ReadingAge is long age ? $"Allowance last checked {HistoryDuration(age)} ago; current allowance may have changed." : "Last-known observations; current allowance may have changed.";
        // Claude is sampled every five minutes, so a few minutes of age is not a delay.
        if (warning == "" && model.ReadingAge > (result.Text("provider") == "claude" ? 360 : 60))
            warning = $"Allowance last checked {HistoryDuration(model.ReadingAge!.Value)} ago; updates are delayed.";
        if (warning != "") display.Children.Add(UsageHistoryPlot.Label(warning, 12, UsageHistoryPlot.Amber));

        bool hasPlot = false;
        var panels = session is null ? new[] { model } : new[] { model, session };
        for (int i = 0; i < panels.Length; ++i)
        {
            var panel = panels[i];
            var forecast = panel.Forecast;
            string rate = forecast is not null && forecast.End.At > panel.Now
                ? $"Lifetime average · {forecast.PercentPerDay.ToString(forecast.PercentPerDay is > 0 and < 0.01 ? "G3" : "0.##")}% / day"
                : "";
            if (session is not null)
            {
                string title = i == 0 ? "Weekly" : "5-hour";
                var heading = UsageHistoryPlot.Label(rate == "" ? title : $"{title}    {rate}", 12, UsageHistoryPlot.Ink);
                heading.FontWeight = Microsoft.UI.Text.FontWeights.SemiBold;
                display.Children.Add(heading);
            }
            if (panel.Segments.Length > 0 && (!panel.Ledger || panel.Remaining.HasValue))
            {
                hasPlot = true;
                var plot = new UsageHistoryPlot(panel, range, sharedEnd, second: i == 1);
                if (i < oldPlots.Length) plot.RestoreInspection(oldPlots[i]);
                display.Children.Add(plot);
                if (i == focused) plot.Focus(focusState);
            }
            else display.Children.Add(UsageHistoryPlot.Label(panel.Ledger && !panel.Remaining.HasValue
                ? "No remaining allowance percentage is available for this search cap."
                : "No recorded history for this window yet. Missing data does not mean no allowance remains.", 13));
        }
        if (!hasPlot) return;

        string legend = panels.Any(p => p.GapConnectors.Length > 0) ? "━ Recorded    ··· Gap" : "━ Recorded";
        if (session is not null) legend += "    ╌ Projection";
        else if (model.Forecast is { } only && only.End.At > model.Now)
        {
            string rate = only.PercentPerDay.ToString(only.PercentPerDay is > 0 and < 0.01 ? "G3" : "0.##");
            legend += $"    ╌ Lifetime average · {rate}% / day";
        }
        display.Children.Add(UsageHistoryPlot.Label(legend, 12));
    }

    // The current balance, reset time and run-out warning of one window.
    private static void AddHistorySummary(StackPanel display, UsageHistoryChart model, string range,
        double? sharedEnd, string? name)
    {
        string current = model.Ledger && model.RemainingCount is long count ? $"{count:N0} searches left" :
            model.Remaining is double remaining ? $"{remaining:0.#}% left" : "Unavailable";
        var value = UsageHistoryPlot.Label(current, 26, UsageHistoryPlot.Ink);
        value.FontWeight = Microsoft.UI.Text.FontWeights.SemiBold;
        string reset = model.ResetAt > model.Now ? "Resets in " + HistoryDuration(model.ResetAt - model.Now) :
            name == "5-hour" && model.ResetAt == 0 && model.Remaining == 100 ? "Window not started" :
            "Reset time unavailable";
        if (model.Segments.Length > 0 && model.ResetAt > (sharedEnd ?? UsageHistoryPlot.EndAt(model, range)))
            reset += " · beyond chart";
        var resetText = UsageHistoryPlot.Label(reset, 12, UsageHistoryPlot.Amber);
        if (name is null)
        {
            resetText.MaxWidth = 145;
            resetText.VerticalAlignment = VerticalAlignment.Center;
            display.Children.Add(HistoryRow(value, resetText));
        }
        else
        {
            var series = name == "5-hour" ? UsageHistoryPlot.SecondSeries : UsageHistoryPlot.Accent;
            var label = UsageHistoryPlot.Label("■ " + name, 12, series);
            display.Children.Add(label);
            display.Children.Add(value);
            display.Children.Add(resetText);
        }

        var forecast = model.Forecast;
        if (forecast is not null && forecast.End.At < model.ResetAt)
        {
            string runout = model.Remaining == 0 ? "Allowance depleted" :
                "May run out in about " + HistoryDuration(forecast.End.At - model.Now);
            display.Children.Add(UsageHistoryPlot.Label(runout, 15, UsageHistoryPlot.Amber));
        }
    }

    private static Grid HistoryRow(params FrameworkElement[] elements)
    {
        var row = new Grid { ColumnSpacing = 10 };
        for (int i = 0; i < elements.Length; ++i)
        {
            row.ColumnDefinitions.Add(new ColumnDefinition { Width = i == 0 ? new GridLength(1, GridUnitType.Star) : GridLength.Auto });
            Grid.SetColumn(elements[i], i);
            row.Children.Add(elements[i]);
        }
        return row;
    }

    private static string HistoryDuration(double seconds) => seconds switch
    {
        < 60 => $"{seconds:0} sec",
        < 3600 => $"{seconds / 60:0} min",
        < 86400 => $"{seconds / 3600:0.#} hour{(Math.Round(seconds / 3600, 1) == 1 ? "" : "s")}",
        _ => $"{seconds / 86400:0.#} day{(Math.Round(seconds / 86400, 1) == 1 ? "" : "s")}"
    };
}
