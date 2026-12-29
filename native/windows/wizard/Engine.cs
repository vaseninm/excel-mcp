// The window decides nothing: excel-live-mcp.exe checks and changes the system
// and answers with codes. This file runs it and reads its answer.
//
// The whole wizard keeps to C# 5, which the compiler inside Windows accepts, so
// that a build needs no SDK.
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading.Tasks;
using System.Web.Script.Serialization;

namespace ExcelMcp.Setup
{
    internal sealed class Problem
    {
        public string Code = "UNKNOWN";
        public string Client = "";
    }

    internal sealed class Assistant
    {
        public string Client = "";
        public bool Present;
        public bool Connected;
        public string Issue = "";
        public string ConfigPath = "";
        public List<string> Choices = new List<string>();
    }

    internal sealed class Workbook
    {
        public string Name = "";
        public bool Connected;
    }

    internal sealed class SetupStatus
    {
        public string State = "";
        public List<string> Problems = new List<string>();
        public List<Assistant> Assistants = new List<Assistant>();
        public List<Workbook> Workbooks = new List<Workbook>();
        public string CertificateExpires = "";
        public string PanelIdentity = "";
        public string PanelCode = "";
    }

    internal sealed class SetupResult
    {
        public bool Ok;
        public List<Problem> Problems = new List<Problem>();
        public SetupStatus Status;
        public string Details = "";
    }

    internal static class Json
    {
        public static Dictionary<string, object> Object(object value)
        {
            return value as Dictionary<string, object> ?? new Dictionary<string, object>();
        }

        public static object Field(Dictionary<string, object> source, string name)
        {
            object value;
            return source.TryGetValue(name, out value) ? value : null;
        }

        public static string Text(Dictionary<string, object> source, string name)
        {
            return Field(source, name) as string ?? "";
        }

        public static bool Flag(Dictionary<string, object> source, string name)
        {
            object value = Field(source, name);
            return value is bool && (bool)value;
        }

        public static IEnumerable<object> List(Dictionary<string, object> source, string name)
        {
            IEnumerable values = Field(source, name) as IEnumerable;
            if (values == null || values is string)
            {
                yield break;
            }
            foreach (object value in values)
            {
                yield return value;
            }
        }
    }

    internal static class Engine
    {
        private const int MaximumLine = 1024 * 1024;

        [DllImport("user32.dll")]
        [return: MarshalAs(UnmanagedType.Bool)]
        private static extern bool AllowSetForegroundWindow(int processId);

        public static Task<SetupResult> Status()
        {
            return Run("status", null, null);
        }

        public static Task<SetupResult> Apply(IEnumerable<string> assistants, IDictionary<string, string> settings, bool trustCertificate, Action<string> step)
        {
            Dictionary<string, object> apply = new Dictionary<string, object>();
            apply["clients"] = new List<string>(assistants).ToArray();
            apply["trust_certificate"] = trustCertificate;
            if (settings.Count > 0)
            {
                apply["config_paths"] = settings;
            }
            Dictionary<string, object> request = new Dictionary<string, object>();
            request["version"] = 1;
            request["apply"] = apply;
            return Run("apply", request, step);
        }

        public static Task<SetupResult> Connect(string identity, string code)
        {
            Dictionary<string, object> panel = new Dictionary<string, object>();
            panel["identity"] = identity;
            panel["code"] = code;
            Dictionary<string, object> request = new Dictionary<string, object>();
            request["version"] = 1;
            request["panel_request"] = panel;
            return Run("connect", request, null);
        }

        private static async Task<SetupResult> Run(string action, object request, Action<string> step)
        {
            SetupResult result = new SetupResult();
            try
            {
                ProcessStartInfo start = new ProcessStartInfo();
                start.FileName = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "excel-live-mcp.exe");
                start.Arguments = "windows-setup " + action;
                start.WorkingDirectory = AppDomain.CurrentDomain.BaseDirectory;
                start.UseShellExecute = false;
                start.CreateNoWindow = true;
                start.RedirectStandardInput = true;
                start.RedirectStandardOutput = true;
                start.RedirectStandardError = true;
                start.StandardOutputEncoding = new UTF8Encoding(false);
                start.StandardErrorEncoding = new UTF8Encoding(false);
                using (Process process = Process.Start(start))
                {
                    // Windows asks about the certificate in the engine's name; its
                    // question must not open behind this window.
                    AllowSetForegroundWindow(process.Id);
                    Task<string> errors = process.StandardError.ReadToEndAsync();
                    if (request != null)
                    {
                        byte[] body = new UTF8Encoding(false).GetBytes(new JavaScriptSerializer().Serialize(request));
                        await process.StandardInput.BaseStream.WriteAsync(body, 0, body.Length);
                        await process.StandardInput.BaseStream.FlushAsync();
                    }
                    process.StandardInput.BaseStream.Close();
                    bool finished = false;
                    string line;
                    while ((line = await process.StandardOutput.ReadLineAsync()) != null)
                    {
                        if (line.Length == 0 || line.Length > MaximumLine)
                        {
                            continue;
                        }
                        Dictionary<string, object> message = Json.Object(new JavaScriptSerializer { MaxJsonLength = MaximumLine }.DeserializeObject(line));
                        string type = Json.Text(message, "type");
                        if (type == "step" && step != null)
                        {
                            step(Json.Text(message, "step"));
                        }
                        else if (type == "result")
                        {
                            Read(message, result);
                            finished = true;
                        }
                    }
                    result.Details = await errors;
                    await Task.Run(new Action(process.WaitForExit));
                    if (!finished)
                    {
                        result.Ok = false;
                        result.Problems.Add(new Problem());
                    }
                }
            }
            catch (Exception error)
            {
                result.Ok = false;
                result.Problems.Add(new Problem());
                result.Details += error.Message;
            }
            return result;
        }

        private static void Read(Dictionary<string, object> message, SetupResult result)
        {
            result.Ok = Json.Flag(message, "ok");
            foreach (object item in Json.List(message, "problems"))
            {
                Dictionary<string, object> fields = Json.Object(item);
                result.Problems.Add(new Problem { Code = Json.Text(fields, "code"), Client = Json.Text(fields, "client") });
            }
            Dictionary<string, object> source = Json.Field(message, "status") as Dictionary<string, object>;
            if (source == null)
            {
                return;
            }
            SetupStatus status = new SetupStatus();
            status.State = Json.Text(source, "state");
            foreach (object code in Json.List(source, "problems"))
            {
                status.Problems.Add(code as string ?? "UNKNOWN");
            }
            foreach (object item in Json.List(source, "clients"))
            {
                Dictionary<string, object> fields = Json.Object(item);
                Assistant assistant = new Assistant();
                assistant.Client = Json.Text(fields, "client");
                assistant.Present = Json.Flag(fields, "present");
                assistant.Connected = Json.Flag(fields, "connected");
                assistant.Issue = Json.Text(fields, "issue");
                assistant.ConfigPath = Json.Text(fields, "config_path");
                foreach (object choice in Json.List(fields, "choices"))
                {
                    assistant.Choices.Add(choice as string ?? "");
                }
                status.Assistants.Add(assistant);
            }
            foreach (object item in Json.List(source, "workbooks"))
            {
                Dictionary<string, object> fields = Json.Object(item);
                status.Workbooks.Add(new Workbook { Name = Json.Text(fields, "name"), Connected = Json.Flag(fields, "connected") });
            }
            status.CertificateExpires = Json.Text(Json.Object(Json.Field(source, "certificate")), "expires");
            Dictionary<string, object> panel = Json.Object(Json.Field(source, "panel_request"));
            status.PanelIdentity = Json.Text(panel, "identity");
            status.PanelCode = Json.Text(panel, "code");
            result.Status = status;
        }
    }
}
