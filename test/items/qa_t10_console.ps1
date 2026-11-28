# QA T10 console helper: run a command line in a real (hidden) console so stdin/stdout are a TTY,
# read the screen buffer back, and optionally send Enter to it.
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;
public static class QaCon {
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool AttachConsole(uint pid);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool FreeConsole();
  [DllImport("kernel32.dll", SetLastError=true, CharSet=CharSet.Unicode)] static extern IntPtr CreateFile(string n, uint acc, uint share, IntPtr sa, uint disp, uint flags, IntPtr t);
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool CloseHandle(IntPtr h);
  [StructLayout(LayoutKind.Sequential)] struct COORD { public short X, Y; }
  [StructLayout(LayoutKind.Sequential)] struct SMALL_RECT { public short L, T, R, B; }
  [StructLayout(LayoutKind.Sequential)] struct CSBI { public COORD size, cur; public ushort attr; public SMALL_RECT win; public COORD max; }
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool GetConsoleScreenBufferInfo(IntPtr h, out CSBI i);
  [DllImport("kernel32.dll", SetLastError=true, CharSet=CharSet.Unicode)] static extern bool ReadConsoleOutputCharacter(IntPtr h, StringBuilder sb, uint len, COORD at, out uint read);
  [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)] struct KEY_EVENT_RECORD { public int down; public ushort rep; public ushort vk; public ushort sc; public char ch; public uint ctl; }
  [StructLayout(LayoutKind.Explicit)] struct INPUT_RECORD { [FieldOffset(0)] public ushort type; [FieldOffset(4)] public KEY_EVENT_RECORD key; }
  [DllImport("kernel32.dll", SetLastError=true)] static extern bool WriteConsoleInput(IntPtr h, INPUT_RECORD[] r, uint n, out uint written);
  const uint RW = 0xC0000000, SHARE = 3, OPEN = 3;
  public static string Screen(uint pid) {
    FreeConsole();
    if (!AttachConsole(pid)) return "ATTACH-FAILED " + Marshal.GetLastWin32Error();
    try {
      IntPtr h = CreateFile("CONOUT$", RW, SHARE, IntPtr.Zero, OPEN, 0, IntPtr.Zero);
      CSBI i; GetConsoleScreenBufferInfo(h, out i);
      var sb = new StringBuilder();
      for (short y = 0; y <= Math.Min((int)i.cur.Y + 1, i.size.Y - 1); y++) {
        var line = new StringBuilder(i.size.X + 1); uint n;
        COORD c; c.X = 0; c.Y = y;
        ReadConsoleOutputCharacter(h, line, (uint)i.size.X, c, out n);
        sb.AppendLine(line.ToString().TrimEnd());
      }
      CloseHandle(h); return sb.ToString();
    } finally { FreeConsole(); }
  }
  public static bool SendEnter(uint pid) {
    FreeConsole();
    if (!AttachConsole(pid)) return false;
    try {
      IntPtr h = CreateFile("CONIN$", RW, SHARE, IntPtr.Zero, OPEN, 0, IntPtr.Zero);
      var r = new INPUT_RECORD[2];
      for (int k = 0; k < 2; k++) { r[k].type = 1; r[k].key.down = k == 0 ? 1 : 0; r[k].key.rep = 1; r[k].key.vk = 13; r[k].key.sc = 28; r[k].key.ch = '\r'; }
      uint w; bool ok = WriteConsoleInput(h, r, 2, out w); CloseHandle(h); return ok;
    } finally { FreeConsole(); }
  }
}
'@

# Starts "cmd /c <line>" in a hidden console and returns the process (keep it alive with a trailing sleep).
function Start-InConsole([string]$line, [int]$holdSeconds = 6) {
  $full = "$line & ping -n $($holdSeconds + 1) 127.0.0.1 > nul"
  $p = Start-Process -PassThru -WindowStyle Hidden cmd.exe -ArgumentList @("/c", ("`"" + $full + "`""))
  $null = $p.Handle
  $p
}
