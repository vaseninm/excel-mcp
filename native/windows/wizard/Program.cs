using System;
using System.Reflection;
using System.Threading;
using System.Windows.Forms;

[assembly: AssemblyTitle("Excel MCP")]
[assembly: AssemblyProduct("Excel MCP")]
[assembly: System.Runtime.Versioning.TargetFramework(".NETFramework,Version=v4.8")]

namespace ExcelMcp.Setup
{
    internal static class Program
    {
        [STAThread]
        private static void Main(string[] arguments)
        {
            bool first;
            using (Mutex single = new Mutex(true, @"Local\ExcelMCPWindow", out first))
            {
                if (!first)
                {
                    return;
                }
                Application.EnableVisualStyles();
                Application.SetCompatibleTextRenderingDefault(false);
                Application.Run(new MainForm(Array.IndexOf(arguments, "/updated") >= 0));
                GC.KeepAlive(single);
            }
        }
    }
}
