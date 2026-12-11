using System.Collections.Concurrent;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Automation;
using Microsoft.UI.Xaml.Automation.Peers;
using Microsoft.UI.Xaml.Automation.Provider;
using Microsoft.UI.Xaml.Controls;
using Microsoft.UI.Xaml.Input;
using Microsoft.UI.Xaml.Media;

namespace Daemon.App;

public sealed partial class MainWindow
{
    private async Task RunSettingsSearchFixtureAsync(Action<string> log, ConcurrentQueue<string> requests)
    {
        void Check(bool passed, string name)
        {
            if (!passed) throw new InvalidOperationException(name);
            log("PASS " + name);
        }
        async Task Until(Func<bool> predicate, string name)
        {
            for (int attempt = 0; attempt < 40 && !predicate(); attempt++) await Task.Delay(75);
            Check(predicate(), name);
        }
        static void Invoke(Button button) =>
            ((IInvokeProvider)FrameworkElementAutomationPeer.CreatePeerForElement(button).GetPattern(PatternInterface.Invoke)).Invoke();
        static IEnumerable<FrameworkElement> Descendants(DependencyObject parent)
        {
            for (int i = 0; i < VisualTreeHelper.GetChildrenCount(parent); i++)
            {
                var child = VisualTreeHelper.GetChild(parent, i);
                if (child is FrameworkElement element) yield return element;
                foreach (var descendant in Descendants(child)) yield return descendant;
            }
        }
        var hwnd = WinRT.Interop.WindowNative.GetWindowHandle(this);
        void Key(int code, int scan)
        {
            var recipient = GetFocus();
            if (recipient == IntPtr.Zero || GetAncestor(recipient, 2) != hwnd) recipient = hwnd;
            if (!PostMessage(recipient, 0x100, code, (scan << 16) | 1) ||
                !PostMessage(recipient, 0x101, code, unchecked((int)0xc0000001) | (scan << 16)))
                throw new InvalidOperationException("Could not send a key to the exact fixture window");
        }

        NavigateSettings(true);
        await RefreshResearchAsync();
        await RefreshMemoryAsync();
        SetBusy();
        var beforeSearch = requests.ToArray();
        var toggle = C<Button>("SettingsSearchToggle");
        var query = C<TextBox>("SettingsSearchQuery");
        var rows = C<StackPanel>("SettingsSearchRows");
        var cards = C<StackPanel>("SettingsCards");
        var drawer = C<Grid>("SettingsSearchDrawer");
        var timezone = C<TextBox>("BudgetTimezone");
        var budget = C<Expander>("SearchBudget");
        bool Focused(Control element) => ReferenceEquals(FocusManager.GetFocusedElement(root.XamlRoot), element);
        Button? FirstResult() => rows.Children.OfType<Button>().FirstOrDefault();
        bool FirstNamed(string match) => FirstResult() is { } row && AutomationProperties.GetName(row).Contains(match, StringComparison.Ordinal);
        TextBlock? Highlight(Button button, string text) => Descendants(button).OfType<TextBlock>().FirstOrDefault(label => label.Text == text);

        await Until(() => toggle.ActualWidth == 44 && toggle.ActualHeight == 44, "44 DIP native search button is rendered");
        Invoke(toggle);
        await Until(() => drawer.Visibility == Visibility.Visible && query.ActualWidth > 0 && Focused(query), "opening gives focus to the native query");
        await Task.Delay(225); // Allow the entrance animation to settle before checking layout.
        Check(query.ActualWidth > toggle.ActualWidth &&
            Math.Abs(query.TransformToVisual(root).TransformPoint(new(query.ActualWidth, 0)).X -
                     toggle.TransformToVisual(root).TransformPoint(new(toggle.ActualWidth, 0)).X) < 2 &&
            query.TransformToVisual(root).TransformPoint(new()).Y >= toggle.TransformToVisual(root).TransformPoint(new(0, toggle.ActualHeight)).Y,
            "drawer expands left and below the launcher");
        query.Text = "brvae";
        await Until(() => cards.Visibility == Visibility.Collapsed && FirstNamed("Web research, Brave Search API key, Value: Saved"), "typo finds saved key status in Web research");
        await Until(() => Highlight(FirstResult()!, "Brave Search API key")?.TextHighlighters.FirstOrDefault()?.Ranges is { Count: 1 } ranges &&
            ranges[0].StartIndex == 0 && ranges[0].Length == 5, "corrected word is highlighted in rendered label");
        var clear = Descendants(query).OfType<Button>().FirstOrDefault(button => button.Name == "DeleteButton");
        Check(clear is { Visibility: Visibility.Visible }, "native clear action is available while typing");
        Invoke(clear!);
        await Until(() => query.Text == "" && cards.Visibility == Visibility.Visible && Focused(query), "clear restores normal cards and keeps query focus");

        timezone.Text = "privatetimezonedraft";
        C<PasswordBox>("BraveKey").Password = "privatebravedraft";
        C<PasswordBox>("NewPassword").Password = "privatepassworddraft";
        foreach (string sentinel in new[] { "privatetimezonedraft", "privatebravedraft", "privatepassworddraft", "privatekeysuffix", "privatememorycontents" })
        {
            query.Text = "timezne";
            await Until(() => FirstNamed("IANA timezone"), "known query renders before privacy probe");
            query.Text = sentinel;
            await Until(() => FirstResult() is null && C<TextBlock>("SettingsSearchCount").Text == "0 matches", "private fixture value is not indexed");
        }
        query.Text = "los angeles";
        await Until(() => FirstNamed("Web research, IANA timezone, Value: America/Los_Angeles"), "committed timezone matches instead of the draft");
        query.Text = "calendar month";
        await Until(() => FirstNamed("Web research, Period, Value: Calendar month"), "saved calendar period uses the display label");
        query.Text = "timezne";
        await Until(() => FirstNamed("IANA timezone") && Focused(query), "live edits preserve query focus");
        Key(13, 0x1c);
        await Until(() => drawer.Visibility == Visibility.Collapsed && budget.IsExpanded && Focused(timezone), "Enter opens the existing budget expander and focuses exact field");
        var viewport = C<ScrollViewer>("SettingsView");
        await Until(() =>
        {
            double top = timezone.TransformToVisual(viewport).TransformPoint(new()).Y;
            return viewport.VerticalOffset > 0 && top >= 0 && top + timezone.ActualHeight <= viewport.ActualHeight;
        }, "landing scrolls the exact field fully into the Settings viewport");
        Check(timezone.Text == "privatetimezonedraft", "landing does not change the existing draft");

        AppWindow.Resize(new Windows.Graphics.SizeInt32(620, 680));
        await Until(() => compactSidebar && toggle.ActualWidth == 44, "search stays available in narrow Settings");
        Invoke(toggle);
        await Until(() => Focused(query), "narrow launcher focuses query");
        query.Text = "red fox";
        await Until(() => FirstNamed("Red fox") && Focused(query), "theme name and selected display value are searchable");
        Key(27, 1);
        await Until(() => drawer.Visibility == Visibility.Collapsed && query.Text == "" && Focused(toggle), "Escape clears, closes and returns focus to magnifier");
        Invoke(toggle);
        await Until(() => Focused(query), "search reopens after Escape");
        query.Text = "sign out";
        await Until(() => FirstNamed("Sign out"), "sign out is searchable without executing it");
        Invoke(FirstResult()!);
        await Until(() => Focused(C<Button>("SignOut")) && currentDialog is null && settingsOpen,
            "invoking a result focuses the existing action without executing it");
        Invoke(toggle);
        await Until(() => Focused(query), "search reopens from a landed action");
        query.Text = "memory";
        await Until(() => FirstNamed("Memory"), "a section heading is reachable");
        NavigateSettings(false);
        NavigateSettings(true);
        Check(drawer.Visibility == Visibility.Collapsed && cards.Visibility == Visibility.Visible && query.Text == "" && rows.Children.Count == 0,
            "route exit leaves no query or results behind");
        Invoke(toggle);
        await Until(() => Focused(query), "search reopens after route change");
        query.Text = "chatgpt";
        await Until(() => FirstResult() is not null, "search can reopen before an account transition");
        ResetAccountView();
        Check(drawer.Visibility == Visibility.Collapsed && query.Text == "" && rows.Children.Count == 0, "account reset clears search state");
        Check(beforeSearch.SequenceEqual(requests), "search, clear and landing make no network requests");
    }
}
