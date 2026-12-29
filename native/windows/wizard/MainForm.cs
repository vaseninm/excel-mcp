using System;
using System.Collections.Generic;
using System.Diagnostics;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Text;
using System.Threading.Tasks;
using System.Windows.Forms;

namespace ExcelMcp.Setup
{
    internal sealed class MainForm : Form
    {
        private sealed class Row
        {
            public string Client;
            public CheckBox Chosen;
            public Label Note;
            public ComboBox Settings;
        }

        private static readonly Color Green = Color.FromArgb(16, 124, 65);
        private static readonly Color Muted = Color.FromArgb(96, 96, 96);
        private static readonly Color Warning = Color.FromArgb(164, 38, 44);

        private readonly Label title = new Label();
        private readonly Label message = new Label();
        private readonly FlowLayoutPanel page = new FlowLayoutPanel();
        private readonly Label assistantsTitle = new Label();
        private readonly TableLayoutPanel assistants = new TableLayoutPanel();
        private readonly Panel consentBox = new Panel();
        private readonly CheckBox consent = new CheckBox();
        private readonly Label problems = new Label();
        private readonly FlowLayoutPanel panelBox = new FlowLayoutPanel();
        private readonly Label panelText = new Label();
        private readonly Label panelCode = new Label();
        private readonly Button panelConnect = new Button();
        private readonly Label workbooks = new Label();
        private readonly ProgressBar progress = new ProgressBar();
        private readonly Button main = new Button();
        private readonly Button refresh = new Button();
        private readonly Button copy = new Button();
        private readonly Button remove = new Button();
        private readonly Timer timer = new Timer();
        private readonly List<Row> rows = new List<Row>();

        private readonly Label consentText = new Label();
        // What the last action reported stays until the next one: the regular
        // status check must not wipe it.
        private readonly List<Problem> reported = new List<Problem>();
        private readonly List<Problem> unread = new List<Problem>(); // Of the last check itself.
        private bool continueUpdate;
        private SetupStatus status;
        private string details = "";
        private bool working;
        private bool reading;

        public MainForm(bool continueUpdate)
        {
            this.continueUpdate = continueUpdate;
            SuspendLayout(); // Scaling to the screen needs all controls in place.
            Text = "Excel MCP";
            Font = SystemFonts.MessageBoxFont;
            AutoScaleDimensions = new SizeF(96F, 96F);
            AutoScaleMode = AutoScaleMode.Dpi;
            ClientSize = new Size(600, 640);
            MinimumSize = new Size(520, 480);
            StartPosition = FormStartPosition.CenterScreen;
            BackColor = Color.White;
            Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath);

            title.AutoSize = true;
            title.Font = new Font(Font.FontFamily, Font.Size * 1.8F, FontStyle.Bold);
            message.AutoSize = true;
            message.ForeColor = Muted;
            message.Margin = new Padding(3, 4, 3, 12);

            assistantsTitle.AutoSize = true;
            assistantsTitle.Text = "Какие приложения будут работать с Excel";
            assistantsTitle.Font = new Font(Font, FontStyle.Bold);
            assistants.AutoSize = true;
            assistants.ColumnCount = 1;
            assistants.Margin = new Padding(0, 4, 0, 12);

            consent.AutoSize = true;
            consent.Text = "Разрешаю добавить сертификат Excel MCP";
            consent.CheckedChanged += delegate { Refit(); };
            consentText.AutoSize = true;
            consentText.ForeColor = Muted;
            consentText.Text = "Панель в Excel открывается только по защищённому адресу на этом компьютере. Сертификат создан здесь же, действует лишь для локального адреса и не передаётся в сеть. Windows покажет своё предупреждение: выберите «Да». При удалении программы сертификат тоже удаляется.";
            FlowLayoutPanel consentFlow = new FlowLayoutPanel();
            consentFlow.AutoSize = true;
            consentFlow.FlowDirection = FlowDirection.TopDown;
            consentFlow.WrapContents = false;
            consentFlow.Controls.Add(consent);
            consentFlow.Controls.Add(consentText);
            consentBox.AutoSize = true;
            consentBox.Margin = new Padding(0, 0, 0, 12);
            consentBox.Controls.Add(consentFlow);

            panelBox.AutoSize = true;
            panelBox.FlowDirection = FlowDirection.TopDown;
            panelBox.WrapContents = false;
            panelBox.Margin = new Padding(0, 0, 0, 12);
            panelText.AutoSize = true;
            panelText.MaximumSize = new Size(520, 0);
            panelText.Text = "Панель в Excel ждёт подключения. Сверьте код с тем, что показан в панели:";
            panelCode.AutoSize = true;
            panelCode.Font = new Font(FontFamily.GenericMonospace, Font.Size * 2.4F, FontStyle.Bold);
            panelCode.AccessibleName = "Код панели";
            panelConnect.AutoSize = true;
            panelConnect.Text = "Коды совпадают, подключить";
            panelConnect.Click += async delegate { await ConnectPanel(); };
            panelBox.Controls.Add(panelText);
            panelBox.Controls.Add(panelCode);
            panelBox.Controls.Add(panelConnect);

            workbooks.AutoSize = true;
            workbooks.UseMnemonic = false;
            workbooks.Margin = new Padding(3, 0, 3, 12);
            problems.AutoSize = true;
            problems.ForeColor = Warning;
            problems.Margin = new Padding(3, 0, 3, 12);
            progress.Style = ProgressBarStyle.Marquee;
            progress.Width = 520;
            progress.Height = 6;
            progress.Visible = false;

            page.Dock = DockStyle.Fill;
            page.FlowDirection = FlowDirection.TopDown;
            page.WrapContents = false;
            page.AutoScroll = true;
            page.Padding = new Padding(24, 20, 24, 12);
            page.Controls.AddRange(new Control[] { title, message, progress, problems, panelBox, workbooks, assistantsTitle, assistants, consentBox });
            page.SizeChanged += delegate { Refit(); };

            main.AutoSize = true;
            main.Padding = new Padding(12, 4, 12, 4);
            main.FlatStyle = FlatStyle.Flat;
            main.BackColor = Green;
            main.ForeColor = Color.White;
            main.Click += async delegate { await Install(); };
            refresh.AutoSize = true;
            refresh.Text = "Проверить снова";
            refresh.Click += async delegate { await Read(true); };
            copy.AutoSize = true;
            copy.Text = "Скопировать сведения";
            copy.Click += delegate { CopyDetails(); };
            remove.AutoSize = true;
            remove.Text = "Удалить…";
            remove.Click += delegate { Uninstall(); };
            FlowLayoutPanel buttons = new FlowLayoutPanel();
            buttons.Dock = DockStyle.Bottom;
            buttons.AutoSize = true;
            buttons.Padding = new Padding(20, 10, 20, 14);
            buttons.BackColor = Color.FromArgb(243, 243, 243);
            buttons.Controls.AddRange(new Control[] { main, refresh, copy, remove });
            Controls.Add(page);
            Controls.Add(buttons);
            AcceptButton = main;
            ResumeLayout(false);
            PerformLayout();

            timer.Interval = 4000;
            timer.Tick += async delegate
            {
                if (WindowState != FormWindowState.Minimized)
                {
                    await Read(false);
                }
            };
            Shown += async delegate { await Read(true); };
            FormClosing += delegate(object sender, FormClosingEventArgs closing)
            {
                // The engine finishes a step that has begun; do not hide it.
                if (working && closing.CloseReason == CloseReason.UserClosing)
                {
                    closing.Cancel = true;
                }
            };
            Display(null);
        }

        private async Task Read(bool visible)
        {
            if (working || reading)
            {
                return;
            }
            reading = true;
            timer.Stop();
            if (visible)
            {
                progress.Visible = true;
                message.Text = "Проверяем…";
            }
            SetupResult result = await Engine.Status();
            reading = false;
            if (IsDisposed || working)
            {
                return;
            }
            progress.Visible = false;
            if (visible)
            {
                reported.Clear();
            }
            unread.Clear();
            unread.AddRange(result.Problems);
            Display(result);
            if (continueUpdate)
            {
                // The installer has only stopped the service to replace files.
                continueUpdate = false;
                if (status != null && status.State == "damaged" && status.Problems.All(code => code == "SERVICE_NOT_READY"))
                {
                    await Install();
                }
            }
        }

        private async Task Install()
        {
            if (working)
            {
                return;
            }
            List<string> chosen = new List<string>();
            Dictionary<string, string> settings = new Dictionary<string, string>();
            foreach (Row row in rows)
            {
                if (!row.Chosen.Checked)
                {
                    continue;
                }
                chosen.Add(row.Client);
                if (row.Settings != null && row.Settings.SelectedItem != null)
                {
                    settings[row.Client] = (string)row.Settings.SelectedItem;
                }
            }
            bool trust = consentBox.Visible && consent.Checked; // Without a question there is no consent.
            Begin();
            SetupResult result = await Engine.Apply(chosen, settings, trust, delegate(string step)
            {
                if (!IsDisposed)
                {
                    message.Text = Texts.Step(step) + "…";
                }
            });
            End(result);
        }

        private async Task ConnectPanel()
        {
            if (working || status == null)
            {
                return;
            }
            string identity = status.PanelIdentity;
            string code = panelCode.Text; // Exactly what the user has compared.
            Begin();
            End(await Engine.Connect(identity, code));
        }

        private void Begin()
        {
            working = true;
            timer.Stop();
            reported.Clear();
            unread.Clear();
            progress.Visible = true;
            problems.Visible = false;
            foreach (Control control in new Control[] { main, refresh, remove, panelConnect, assistants, consentBox })
            {
                control.Enabled = false;
            }
        }

        private void End(SetupResult result)
        {
            working = false;
            reported.AddRange(result.Problems);
            progress.Visible = false;
            foreach (Control control in new Control[] { refresh, remove, panelConnect, assistants, consentBox })
            {
                control.Enabled = true;
            }
            Display(result);
        }

        private void Display(SetupResult result)
        {
            if (result != null && result.Status != null)
            {
                status = result.Status;
                Fill();
            }
            if (result != null && result.Details.Length > 0)
            {
                details = result.Details;
            }
            string state = status == null ? "" : status.State;
            bool answered = status != null || result != null;
            bool installed = state == "installed";
            bool absent = state == "absent";
            title.Text = installed ? "Excel MCP готов" : absent ? "Подключите Excel к ассистентам" : status == null ? "Excel MCP" : "Нужно внимание";
            message.Text = installed ? "Откройте книгу в Excel и выберите «Главная» → «Надстройки» → «Excel MCP». Если Excel уже был открыт, закройте все его окна и откройте снова. У каждой книги своя панель."
                : absent ? "Ассистенты смогут читать и изменять книги, которые вы открыли в Excel."
                : !answered ? "Проверяем…" : status == null ? "Не удалось проверить установку. Нажмите «Проверить снова»." : "Нажмите «Починить подключение»: настройки и книги останутся на месте.";
            main.Text = absent ? "Установить" : "Починить подключение";
            main.Visible = remove.Visible = status != null;
            remove.Visible = status != null && !absent;
            assistantsTitle.Visible = assistants.Visible = status != null;
            consentBox.Visible = status != null && (absent || status.Problems.Contains("CERTIFICATE_UNTRUSTED"));

            List<string> lines = new List<string>();
            foreach (Problem problem in reported.Concat(unread))
            {
                lines.Add((problem.Client.Length == 0 ? "" : Texts.Name(problem.Client) + ": ") + Texts.Problem(problem.Code));
            }
            if (status != null)
            {
                lines.AddRange(status.Problems.Select(Texts.Problem));
            }
            problems.Text = string.Join(Environment.NewLine + Environment.NewLine, lines.Distinct());
            problems.Visible = lines.Count > 0;

            panelBox.Visible = status != null && status.PanelCode.Length > 0;
            panelCode.Text = status == null ? "" : status.PanelCode;
            List<string> books = status == null ? new List<string>() : status.Workbooks.Where(book => book.Connected).Select(book => "• " + book.Name).ToList();
            workbooks.Visible = books.Count > 0;
            workbooks.Text = "Подключённые книги:" + Environment.NewLine + string.Join(Environment.NewLine, books);
            Refit();
            if (status != null && !absent)
            {
                timer.Start(); // A waiting panel appears here by itself.
            }
        }

        // The list keeps the user's marks while the status is read again.
        private void Fill()
        {
            Dictionary<string, bool> marks = rows.ToDictionary(row => row.Client, row => row.Chosen.Checked);
            Dictionary<string, object> choices = rows.Where(row => row.Settings != null).ToDictionary(row => row.Client, row => row.Settings.SelectedItem);
            bool same = rows.Select(row => row.Client).SequenceEqual(status.Assistants.Select(assistant => assistant.Client)) &&
                rows.Zip(status.Assistants, (row, assistant) => (row.Settings == null ? 0 : row.Settings.Items.Count) == assistant.Choices.Count).All(equal => equal);
            if (!same)
            {
                assistants.SuspendLayout();
                while (assistants.Controls.Count > 0)
                {
                    assistants.Controls[0].Dispose();
                }
                rows.Clear();
                foreach (Assistant assistant in status.Assistants)
                {
                    Row row = new Row();
                    row.Client = assistant.Client;
                    row.Chosen = new CheckBox { AutoSize = true, Text = Texts.Name(assistant.Client), Margin = new Padding(3, 6, 3, 0) };
                    row.Chosen.CheckedChanged += delegate { Refit(); };
                    row.Note = new Label { AutoSize = true, ForeColor = Muted, Margin = new Padding(20, 0, 3, 2) };
                    assistants.Controls.Add(row.Chosen);
                    assistants.Controls.Add(row.Note);
                    if (assistant.Choices.Count > 0)
                    {
                        row.Settings = new ComboBox { DropDownStyle = ComboBoxStyle.DropDownList, Width = Scaled(480), Margin = new Padding(22, 0, 3, 4) };
                        row.Settings.AccessibleName = "Файл настроек " + Texts.Name(assistant.Client);
                        row.Settings.Items.AddRange(assistant.Choices.ToArray());
                        row.Settings.SelectedIndexChanged += delegate { Refit(); };
                        assistants.Controls.Add(row.Settings);
                    }
                    rows.Add(row);
                }
                assistants.ResumeLayout();
            }
            for (int index = 0; index < rows.Count; index++)
            {
                Row row = rows[index];
                Assistant assistant = status.Assistants[index];
                bool usable = assistant.Present && (assistant.Issue.Length == 0 || assistant.Issue == "CLIENT_ENTRY_MISSING");
                row.Chosen.Enabled = usable && !assistant.Connected;
                bool mark;
                row.Chosen.Checked = assistant.Connected || usable && (marks.TryGetValue(row.Client, out mark) ? mark : status.State == "absent" || assistant.Issue.Length > 0);
                row.Note.ForeColor = assistant.Issue.Length > 0 ? Warning : Muted;
                row.Note.Text = assistant.Issue.Length > 0 ? Texts.Problem(assistant.Issue) : assistant.Connected ? "Подключено" : assistant.Present ? "" : "Не найдено на этом компьютере";
                row.Note.Visible = row.Note.Text.Length > 0;
                if (row.Settings != null)
                {
                    object choice;
                    row.Settings.Visible = !assistant.Connected;
                    if (choices.TryGetValue(row.Client, out choice) && choice != null)
                    {
                        row.Settings.SelectedItem = choice;
                    }
                    else if (assistant.ConfigPath.Length > 0)
                    {
                        row.Settings.SelectedItem = assistant.ConfigPath;
                    }
                }
            }
        }

        private int Scaled(int value)
        {
            return (int)(value * CurrentAutoScaleDimensions.Width / 96F);
        }

        private void Refit()
        {
            int width = Math.Max(300, page.ClientSize.Width - page.Padding.Horizontal - 8);
            foreach (Control control in new Control[] { title, message, problems, workbooks, panelText, consentText })
            {
                control.MaximumSize = new Size(width, 0);
            }
            foreach (Row row in rows)
            {
                row.Note.MaximumSize = new Size(width - 24, 0);
            }
            bool chosen = rows.All(row => !row.Chosen.Checked || row.Settings == null || row.Settings.SelectedItem != null);
            foreach (Row row in rows.Where(item => item.Settings != null && item.Chosen.Enabled))
            {
                // Otherwise the main button would be off without a reason.
                bool open = row.Chosen.Checked && row.Settings.SelectedItem == null;
                string choose = Texts.Problem("CLIENT_CHOICE");
                if (open && row.Note.Text.Length == 0 || !open && row.Note.Text == choose)
                {
                    row.Note.Text = open ? choose : "";
                    row.Note.Visible = open;
                }
            }
            main.Enabled = !working && status != null && chosen && (!consentBox.Visible || consent.Checked);
        }

        private void CopyDetails()
        {
            StringBuilder text = new StringBuilder();
            text.AppendLine("Excel MCP " + Application.ProductVersion + ", " + Environment.OSVersion.VersionString);
            if (status != null)
            {
                text.AppendLine("state: " + status.State);
                text.AppendLine("problems: " + string.Join(", ", status.Problems));
                foreach (Assistant assistant in status.Assistants)
                {
                    text.AppendLine(assistant.Client + ": present=" + assistant.Present + " connected=" + assistant.Connected + " " + assistant.Issue);
                }
            }
            // The profile folder names the person.
            string home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
            string shown = details;
            if (home.Length > 3)
            {
                shown = shown.Replace(home, "%USERPROFILE%").Replace(home.Replace('\\', '/'), "%USERPROFILE%");
            }
            text.AppendLine(shown);
            try
            {
                Clipboard.SetText(text.ToString());
                copy.Text = "Скопировано";
            }
            catch (System.Runtime.InteropServices.ExternalException)
            {
                copy.Text = "Буфер занят, повторите";
            }
        }

        private void Uninstall()
        {
            string uninstaller = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "unins000.exe");
            if (!File.Exists(uninstaller))
            {
                MessageBox.Show(this, "Удалите Excel MCP в параметрах Windows: «Приложения» → «Установленные приложения».", Text);
                return;
            }
            try
            {
                Process.Start(uninstaller);
                Close();
            }
            catch (System.ComponentModel.Win32Exception)
            {
                // The user has changed their mind in the system's question.
            }
        }
    }
}
