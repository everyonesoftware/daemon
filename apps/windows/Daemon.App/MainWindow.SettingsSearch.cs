using System.Globalization;
using System.Text.Json.Nodes;
using Daemon.Core;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Documents;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;
using Microsoft.UI.Xaml.Media.Animation;
using Windows.System;

namespace Daemon.App;

public sealed partial class MainWindow
{
    private sealed record SearchDestination(SettingSearchEntry Entry, FrameworkElement Section,
        FrameworkElement? Target, Expander? Disclosure);

    private bool settingsSearchOpen, settingsSearchComposing;
    private long settingsSearchNavigation, settingsSearchRevision;
    private string settingsInstalledVersion = "";
    private bool? savedMemoryEnabled;
    private string renderedSettingsQuery = "";
    private SettingSearchEntry[] renderedSettingsIndex = [];
    private Storyboard? settingsSearchReveal;

    private void WireSettingsSearch(string? installedVersion)
    {
        settingsInstalledVersion = installedVersion ?? "";
        var query = C<TextBox>("SettingsSearchQuery");
        var rows = C<StackPanel>("SettingsSearchRows");
        C<Button>("SettingsSearchToggle").Click += (_, _) => SetSettingsSearchOpen(!settingsSearchOpen, focus: true);
        query.TextChanged += (_, _) => RenderSettingsSearch();
        query.TextCompositionStarted += (_, _) => settingsSearchComposing = true;
        query.TextCompositionEnded += (_, _) => settingsSearchComposing = false;
        query.LostFocus += (_, _) => settingsSearchComposing = false;
        C<Grid>("SettingsRoute").PreviewKeyDown += (_, e) =>
        {
            if (!settingsSearchOpen || settingsSearchComposing) return;
            if (e.Key == VirtualKey.Escape)
            {
                e.Handled = true;
                if (!e.KeyStatus.WasKeyDown) SetSettingsSearchOpen(false, focus: true);
                return;
            }
            var focused = FocusManager.GetFocusedElement(root.XamlRoot);
            if (ReferenceEquals(focused, query) && (e.Key is VirtualKey.Enter or VirtualKey.Down) &&
                renderedSettingsQuery != query.Text.Trim()) RenderSettingsSearch();
            var buttons = rows.Children.OfType<Button>().ToArray();
            int index = focused is Button button ? Array.IndexOf(buttons, button) : -1;
            if (ReferenceEquals(focused, query) && e.Key == VirtualKey.Enter && buttons.Length > 0)
            {
                e.Handled = true;
                if (!e.KeyStatus.WasKeyDown && buttons[0].Tag is string id) JumpToSetting(id, settingsSearchRevision);
            }
            else if (e.Key == VirtualKey.Down && buttons.Length > 0 && (ReferenceEquals(focused, query) || index >= 0))
            {
                e.Handled = true;
                buttons[Math.Min(index + 1, buttons.Length - 1)].Focus(FocusState.Keyboard);
            }
            else if (e.Key == VirtualKey.Up && index >= 0)
            {
                e.Handled = true;
                if (index == 0) query.Focus(FocusState.Keyboard);
                else buttons[index - 1].Focus(FocusState.Keyboard);
            }
        };
    }

    private void SetSettingsSearchOpen(bool open, bool focus = false)
    {
        if (open && (closed || !settingsOpen || client is null)) return;
        settingsSearchNavigation++;
        if (settingsSearchOpen == open) return;
        settingsSearchOpen = open;
        var query = C<TextBox>("SettingsSearchQuery");
        var drawer = C<Grid>("SettingsSearchDrawer");
        var toggle = C<Button>("SettingsSearchToggle");
        string label = open ? "Close settings search" : "Search settings";
        AutomationProperties.SetName(toggle, label);
        ToolTipService.SetToolTip(toggle, label);
        C<FontIcon>("SettingsSearchGlyph").Glyph = open ? "\uE711" : "\uE721";
        toggle.Background = open ? ActiveSettings : Transparent;
        if (open) toggle.Foreground = Accent;
        else toggle.ClearValue(Control.ForegroundProperty);
        settingsSearchReveal?.Stop();
        settingsSearchReveal = null;
        drawer.Visibility = open ? Visibility.Visible : Visibility.Collapsed;
        if (open) RevealSettingsSearch(drawer);
        else
        {
            settingsSearchComposing = false;
            query.Text = "";
        }
        RenderSettingsSearch();
        if (focus) (open ? (Control)query : toggle).Focus(FocusState.Programmatic);
    }

    private void RevealSettingsSearch(Grid drawer)
    {
        if (!new Windows.UI.ViewManagement.UISettings().AnimationsEnabled) return;
        drawer.RenderTransform = new TranslateTransform();
        var reveal = new Storyboard();
        void Animate(string property, double from, double to)
        {
            var animation = new DoubleAnimation { From = from, To = to, Duration = new Duration(TimeSpan.FromMilliseconds(180)),
                EasingFunction = new QuadraticEase { EasingMode = EasingMode.EaseOut } };
            Storyboard.SetTarget(animation, drawer);
            Storyboard.SetTargetProperty(animation, property);
            reveal.Children.Add(animation);
        }
        Animate("(UIElement.RenderTransform).(TranslateTransform.X)", 72, 0);
        Animate("(UIElement.RenderTransform).(TranslateTransform.Y)", -12, 0);
        Animate("Opacity", 0, 1);
        settingsSearchReveal = reveal;
        reveal.Begin();
    }

    private void RenderSettingsSearch()
    {
        string text = settingsSearchOpen ? C<TextBox>("SettingsSearchQuery").Text.Trim() : "";
        if (text.Length == 0 && renderedSettingsQuery.Length == 0) return;
        bool active = text.Length > 0;
        bool queryChanged = renderedSettingsQuery != text;
        var index = active ? SettingsSearchIndex().Select(x => x.Entry).ToArray() : [];
        if (!queryChanged && renderedSettingsIndex.SequenceEqual(index)) return;
        renderedSettingsQuery = text;
        renderedSettingsIndex = index;
        long revision = ++settingsSearchRevision;
        var rows = C<StackPanel>("SettingsSearchRows");
        string? oldFocus = root.XamlRoot is not null && FocusManager.GetFocusedElement(root.XamlRoot) is Button focused &&
            rows.Children.Contains(focused) ? focused.Tag as string : null;
        C<StackPanel>("SettingsCards").Visibility = active ? Visibility.Collapsed : Visibility.Visible;
        C<StackPanel>("SettingsSearchResults").Visibility = active ? Visibility.Visible : Visibility.Collapsed;
        rows.Children.Clear();
        var count = C<TextBlock>("SettingsSearchCount");
        count.Text = "";
        if (queryChanged && settingsSearchOpen) C<ScrollViewer>("SettingsView").ChangeView(null, 0, null, true);
        if (!active) return;

        var results = SettingsSearch.Find(index, text);
        count.Text = results.Count == 1 ? "1 match" : $"{results.Count} matches";
        if (results.Count == 0)
        {
            var empty = new StackPanel { Spacing = 4 };
            empty.Children.Add(new TextBlock { Text = "No settings found", FontWeight = Microsoft.UI.Text.FontWeights.SemiBold });
            empty.Children.Add(new TextBlock { Text = "Try a shorter word, a setting name, or a displayed value.", TextWrapping = TextWrapping.Wrap, Foreground = Muted });
            rows.Children.Add(new Border { Padding = new Thickness(14), Background = palette[PaletteRole.Surface],
                BorderBrush = palette[PaletteRole.Border], BorderThickness = new Thickness(1), CornerRadius = new CornerRadius(7), Child = empty });
        }
        Button? replacement = null;
        foreach (var result in results)
        {
            var entry = result.Entry;
            string section = entry.Section.Length == 0 ? "Settings" : entry.Section;
            var labels = new StackPanel { Spacing = 2 };
            labels.Children.Add(SettingsSearchText(section, 12, Muted, result.Section));
            var title = SettingsSearchText(entry.Name, 14, null, result.Name);
            title.FontWeight = Microsoft.UI.Text.FontWeights.SemiBold;
            labels.Children.Add(title);
            if (entry.Value.Length != 0) labels.Children.Add(SettingsSearchText(entry.Value, 12, Muted, result.Value, "Value: "));
            var row = new Grid { ColumnSpacing = 10 };
            row.ColumnDefinitions.Add(new ColumnDefinition());
            row.ColumnDefinitions.Add(new ColumnDefinition { Width = GridLength.Auto });
            var next = new FontIcon { Glyph = "\uE76C", FontSize = 11, Foreground = Muted, VerticalAlignment = VerticalAlignment.Center };
            Grid.SetColumn(next, 1);
            row.Children.Add(labels);
            row.Children.Add(next);
            var button = new Button { Content = row, Tag = entry.Id, MinHeight = 62, Padding = new Thickness(14, 8, 14, 8),
                HorizontalAlignment = HorizontalAlignment.Stretch, HorizontalContentAlignment = HorizontalAlignment.Stretch,
                Background = palette[PaletteRole.Surface], BorderBrush = palette[PaletteRole.Border], CornerRadius = new CornerRadius(7) };
            AutomationProperties.SetName(button, $"{section}, {entry.Name}" + (entry.Value.Length == 0 ? "" : $", Value: {entry.Value}"));
            button.Click += (_, _) => JumpToSetting(entry.Id, revision);
            rows.Children.Add(button);
            if (entry.Id == oldFocus) replacement = button;
        }
        if (oldFocus is not null) (replacement as Control ?? C<TextBox>("SettingsSearchQuery")).Focus(FocusState.Programmatic);
    }

    private TextBlock SettingsSearchText(string text, int size, Brush? foreground, IReadOnlyList<SettingSearchSpan> spans, string prefix = "")
    {
        var block = new TextBlock { Text = prefix + text, FontSize = size, TextWrapping = TextWrapping.Wrap };
        if (foreground is not null) block.Foreground = foreground;
        if (spans.Count == 0) return block;
        var highlight = new TextHighlighter { Background = palette[PaletteRole.PrimaryBackground], Foreground = palette[PaletteRole.OnAccent] };
        foreach (var span in spans) highlight.Ranges.Add(new TextRange { StartIndex = prefix.Length + span.Start, Length = span.Length });
        block.TextHighlighters.Add(highlight);
        return block;
    }

    private void JumpToSetting(string id, long revision)
    {
        if (closed || !settingsOpen || !settingsSearchOpen || client is not { } owner || settingsSearchRevision != revision ||
            renderedSettingsQuery != C<TextBox>("SettingsSearchQuery").Text.Trim()) return;
        var destination = SettingsSearchIndex().FirstOrDefault(item => item.Entry.Id == id);
        if (destination is null) return;
        long epoch = accountEpoch;
        SetSettingsSearchOpen(false, focus: true);
        long navigation = settingsSearchNavigation;
        DispatcherQueue.TryEnqueue(Microsoft.UI.Dispatching.DispatcherQueuePriority.Low, () =>
        {
            if (!IsCurrentSession(owner, epoch) || !settingsOpen || navigation != settingsSearchNavigation) return;
            var target = destination.Target;
            if (destination.Disclosure is { } disclosure && IsVisibleSetting(disclosure)) disclosure.IsExpanded = true;
            if (target is Expander expander && IsVisibleSetting(expander)) expander.IsExpanded = true;
            var viewport = C<ScrollViewer>("SettingsView");
            viewport.UpdateLayout();
            if (target is null || !IsVisibleSetting(target)) target = destination.Section;
            if (target is Control { IsEnabled: true, IsTabStop: true } control) control.Focus(FocusState.Programmatic);
            // WinUI's focus-driven bring-into-view may target only the editable portion of a
            // control, leaving its header clipped. Land the entire field using page coordinates.
            viewport.UpdateLayout();
            var column = C<Grid>("SettingsColumn");
            double top = target.TransformToVisual(column).TransformPoint(new()).Y;
            viewport.ChangeView(null, Math.Clamp(top - 12, 0, viewport.ScrollableHeight), null, true);
        });
    }

    private bool IsVisibleSetting(FrameworkElement target)
    {
        for (DependencyObject? element = target; element is not null; element = VisualTreeHelper.GetParent(element))
        {
            if (element is FrameworkElement { Visibility: Visibility.Collapsed }) return false;
            if (element == C<Grid>("SettingsRoute")) return true;
        }
        return false;
    }

    // Explicit allowlist: never walk UI text, edit buffers or raw account payloads for search.
    private IEnumerable<SearchDestination> SettingsSearchIndex()
    {
        string section = "Appearance";
        FrameworkElement host = C<ContentControl>("AppearanceSection");
        SearchDestination Item(string name, string id, string? value = null, Expander? disclosure = null) =>
            new(new(id, name, value ?? "", section), host, settingsControls.GetValueOrDefault(id) as FrameworkElement, disclosure);
        SearchDestination Heading(string id) => new(new(id, section, "", ""), host, null, null);
        static string OnOff(bool value) => value ? "On" : "Off";

        yield return Heading("appearance");
        yield return Item("Theme", "AppearanceChoices", selectedTheme.Name);
        if (C<StackPanel>("AppearanceChoices").Children.FirstOrDefault() is RadioButtons choices)
            foreach (var choice in choices.Items.OfType<RadioButton>())
                if (choice.Tag is DaemonTheme theme)
                    yield return new(new("theme:" + theme.Id, theme.Name, "", section), host, choice, null);

        section = "Updates"; host = C<ContentControl>("UpdatesSection");
        yield return Heading("updates");
        yield return Item("Current version", "installed-version", settingsInstalledVersion);
        yield return Item("Check for updates", "check-updates");
        if (renderedOffer is not null)
        {
            yield return Item("Available version", "offered-version", renderedOffer.ToString());
            yield return Item("What’s new", "WhatsNew");
            yield return Item("Download update", "download-update");
            yield return Item("Restart and install", "restart-update");
        }

        section = "Server connection"; host = C<ContentControl>("ConnectionSection");
        yield return Heading("connection");
        yield return Item("Server address", "ServerDescription"); // Do not index the household host name.
        yield return Item("Test connection", "TestConnection");
        yield return Item("Change server", "ChangeServer");

        section = "ChatGPT connection"; host = C<ContentControl>("ChatGPTSection");
        yield return Heading("chatgpt");
        yield return Item("Connection status", "RefreshConnection", C<TextBlock>("ConnectionBadge").Text.TrimEnd(' ', '↻'));
        yield return Item("Active ChatGPT account", "Accounts");
        yield return Item("Continue with ChatGPT", "ConnectChatGPT");
        yield return Item("Add account", "AddAccount");
        yield return Item("Disconnect", "DisconnectAccount");
        if (device is not null)
        {
            yield return Item("Open verification page", "VerifyDevice");
            yield return Item("Check approval", "PollDevice");
            yield return Item("Cancel sign-in", "CancelDevice");
        }
        yield return Item("Allowance", "AllowanceHeading");
        yield return Item("Refresh allowance", "RefreshAllowance");
        yield return Item("View usage history", "UsageHistory");
        yield return Item("About allowance", "AboutAllowance");
        yield return Item("Resets", "ResetsSection");
        yield return Item("Use a reset", "UseReset");
        yield return Item("Reset history", "ResetHistory");

        // Account email and the sign-in link are never indexed.
        section = "Claude connection"; host = C<ContentControl>("ClaudeSection");
        yield return Heading("claude");
        yield return Item("Claude connection status", "RefreshClaude", ClaudeConnection.StatusLabel(claude));
        if (claude.Flag("connected"))
        {
            yield return Item("Use Claude for new messages", "ClaudeActive", OnOff(claude.Flag("active")));
            yield return Item("Plan usage", "ClaudeUsageHeading");
            yield return Item("View Claude usage history", "ClaudeHistory");
            yield return Item("Disconnect Claude", "ClaudeDisconnect");
        }
        else if (claude.Flag("supported")) yield return Item("Sign in to Claude", "ClaudeSignIn");

        section = "Web research"; host = C<ContentControl>("ResearchSection");
        yield return Heading("research");
        var research = researchSettings as JsonObject;
        string? braveStatus = research?["configured"] is JsonValue configured && configured.TryGetValue<bool>(out bool saved)
            ? saved ? "Saved" : "Not connected" : null;
        yield return Item("Brave Search API key", "BraveKey", braveStatus);
        yield return Item("Verify and save key", "SaveBraveKey");
        yield return Item("Check connection", "CheckBraveKey");
        yield return Item("Remove key", "RemoveBraveKey");
        yield return Item("View search usage history", "ResearchHistory");
        var budgetDisclosure = C<Expander>("SearchBudget");
        var budget = research?["budget"] as JsonObject;
        static string? StringValue(JsonNode? node) => node is JsonValue value && value.TryGetValue<string>(out var text) ? text : null;
        yield return Item("Search budget", "SearchBudget");
        yield return Item("Limit searches", "BudgetEnabled", budget?["enabled"] is JsonValue limit && limit.TryGetValue<bool>(out bool limited)
            ? OnOff(limited) : null, budgetDisclosure);
        yield return Item("Maximum searches", "BudgetMaximum", budget?["maximum"] is JsonValue maximum && maximum.TryGetValue<int>(out int max)
            ? max.ToString(CultureInfo.CurrentCulture) : null, budgetDisclosure);
        yield return Item("Period", "BudgetPeriod", BudgetPeriodChoice(StringValue(budget?["period"]) ?? "")?.Content as string, budgetDisclosure);
        yield return Item("IANA timezone", "BudgetTimezone", StringValue(budget?["timezone"]), budgetDisclosure);
        yield return Item("Save budget", "SaveBudget", disclosure: budgetDisclosure);

        section = "Permissions"; host = C<ContentControl>("PermissionsSection");
        yield return Heading("permissions");
        string scope = string.Join(" · ", permissionGrants.Select(grant => grant.Duration == SearchDuration.Always ? "All conversations" : "One conversation").Distinct());
        yield return Item("Search permissions", "PermissionGrants", scope.Length > 0 ? scope :
            accountView.IsLoaded(SettingsSection.Permissions) ? "No saved search permissions" : null);
        yield return Item("Refresh permissions", "RefreshPermissions");
        if (permissionActions.Count > 0)
            yield return new(new("revoke-permission", "Revoke search permission", "", section), host, permissionActions[0], null);

        section = "Memory"; host = C<ContentControl>("MemorySection");
        yield return Heading("memory");
        yield return Item("Include saved memory in new chats", "MemoryEnabled", savedMemoryEnabled is bool enabled ? OnOff(enabled) : null);
        yield return Item("Add memory", "AddMemory");
        yield return Item("Export memory", "ExportMemory");
        yield return Item("Edit or delete saved memory", "MemoryEntries");

        section = "Reset password"; host = C<ContentControl>("PasswordSection");
        yield return Heading("password");
        yield return Item("Current password", "CurrentPassword");
        yield return Item("New password", "NewPassword");
        yield return Item("Confirm new password", "ConfirmPassword");
        yield return Item("Update password", "ResetPassword");

        section = "Sign out"; host = C<ContentControl>("SignOutSection");
        yield return Item("Sign out", "SignOut");
    }
}
