# Install envpin on Windows

This guide takes you from nothing to a working envpin in 8 steps, in about 10 minutes. Do the
steps in order. Each step tells you exactly what to type, what you should see, and what to do if
you see something else. Do not skip the check steps: they confirm that the step before really
worked.

| Part | Steps | What you get |
| --- | --- | --- |
| [1. Install the program](#part-1-install-the-program) | 1–2 | The `ep` command works |
| [2. Server setup](#part-2-server-setup) | 3–4 | The server runs and starts by itself |
| [3. Client setup](#part-3-client-setup) | 5–6 | `ep` is connected and logged in |
| [4. `ep load` setup](#part-4-ep-load-setup) | 7–8 | Secrets load into your terminal |

**What you need:** Windows 10 or 11 (64-bit) and PowerShell. You do **not** need administrator
rights.

**How to open PowerShell:** press the Windows key, type `PowerShell`, and press Enter. A window
with a `PS C:\Users\...>` prompt opens. In this guide, "open a new PowerShell window" always
means: do this again, so that you get a fresh window.

---

## Part 1. Install the program

### Step 1. Install `ep`

Open PowerShell and paste this line, then press Enter:

```powershell
irm https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.ps1 | iex
```

**You should see**, among other lines:

```text
SHA-256 checksum OK.

envpin v1.3.0 installed to C:\Users\<you>\AppData\Local\Programs\envpin\ep.exe
Added C:\Users\<you>\AppData\Local\Programs\envpin to your user PATH. Open a new PowerShell window to use it.
```

The last line can also say `... is already on your user PATH.` That is fine too.

**If you see something else:**

- A red error that mentions `Download failed` or `Unable to connect`: check your internet
  connection and run the line again.
- `SHA-256 mismatch`: the download was damaged. Run the line again. If it keeps happening, do not
  use the file, and [open an issue](https://github.com/kernelv5/envpin/issues).

> ✅ **Step 1 done. You are 10% done.**

### Step 2. Check that `ep` is installed properly

**Close this PowerShell window and open a new one.** This is required: the window you used in
step 1 does not know about the new program yet.

In the new window, run:

```powershell
ep server status
```

**You should see** these lines (the rest of the output can differ):

```text
Server:      not running
Auto-start:  not installed
This ep:     envpin 1.3.0

The server is not installed. To install and start it, run: ep server install
```

This means `ep` is installed properly: the command is found and it is the new version.

**If you see something else:**

- `ep : The term 'ep' is not recognized ...`: you are still in an old window. Close **all**
  PowerShell windows, open a new one and try again. If it still fails, sign out of Windows and
  sign in again.
- `This ep:` shows an older version: an older copy of `ep` is found first. Run
  `Get-Command ep -All` to see where the copies are, and delete the old one.

> ✅ **Step 2 done. The program is installed. You are 20% done.**

---

## Part 2. Server setup

The server keeps your secrets, encrypted, on this computer. You set it up once.

### Step 3. Start the server

In the same window, run:

```powershell
ep server install
```

**You should see:**

```text
envpin is installed and running.

  Address:     http://127.0.0.1:7700  (the web UI is at the same address)
  Auto-start:  starts at sign-in (current user)
  Data:        C:\Users\<you>\AppData\Roaming\envpin\data

Your admin credentials. Save them in a password manager:
  Admin token:   epk_...
  Web UI login:  admin / ...
  They are also in C:\Users\<you>\AppData\Roaming\envpin\data\admin-token.txt
  Delete that file once you have saved them.
```

**Now, before you go on:**

1. Copy the **Admin token** (the whole value that starts with `epk_`) and the **Web UI login**
   password into a password manager. You need the token in step 5.
2. Keep this window open until you finish step 5, so you can copy the token from it.

**If you see something else:**

- `Admin credentials: created earlier` instead of a token: a server was set up on this computer
  before, and its token was shown then. If you do not have it any more, run
  `ep server reset-admin` to get a new one.
- Any red error: go on with step 4 anyway. `ep server status` shows what is wrong. If the error
  mentions the port, another program uses port 7700; see the [full install guide](install.md)
  to choose another port.

> ✅ **Step 3 done. The server is running. You are 35% done.**

### Step 4. Check the server setup

Run:

```powershell
ep server status
```

**You should see:**

```text
Server:      running, envpin 1.3.0 (api v1)
Auto-start:  yes, starts at sign-in (current user)
Address:     http://127.0.0.1:7700  (the web UI is at the same address)
...
Everything is set up. Lost the admin credentials? Run: ep server reset-admin
```

Check the two lines that matter:

- `Server: running`: the server works now.
- `Auto-start: yes`: it starts by itself every time you sign in to Windows. You never need to
  start it by hand or keep a window open for it.

Optional: open <http://127.0.0.1:7700> in your browser. You should see the envpin login page.
Sign in with `admin` and the Web UI password from step 3.

**If you see something else:**

- `Server: not running`: run `ep server start`, then `ep server status` again.
- `Auto-start: not installed`: step 3 did not finish. Run `ep server install` again.

> ✅ **Step 4 done. The server is set up and checked. You are 50% done.**

---

## Part 3. Client setup

The client is the `ep` command you type. It needs to know where the server is, and it needs your
token to log in.

### Step 5. Connect `ep` to the server

**Open a second PowerShell window** (keep the first one open so you can copy the token). In the
second window, run:

```powershell
ep configure
```

It asks three questions. Answer them like this:

| It asks | You do |
| --- | --- |
| `Server host [127.0.0.1]:` | Press **Enter** |
| `Server port [7700]:` | Press **Enter** |
| `Token:` | Paste the admin token from step 3 (right-click pastes in PowerShell), then press **Enter** |

**Nothing appears while you paste the token.** That is on purpose: the token is hidden so nobody
can read it over your shoulder. Paste once and press Enter.

**You should see**, among other lines:

```text
Server set to http://127.0.0.1:7700
Logged in as admin (admin) on http://127.0.0.1:7700.
```

**If you see something else:**

- `The server rejected this token. Try again, or press Enter to skip.`: the paste was wrong.
  Paste it again at the new `Token:` prompt. Make sure you copied the whole value, starting with
  `epk_`, with no space before or after it.
- `cannot reach a server at ...`: the server is not running. Go back to step 4.

> ✅ **Step 5 done. `ep` is connected. You are 65% done.**

### Step 6. Check the client setup

Run:

```powershell
ep ping
```

**You should see:**

```text
status: ok
server: http://127.0.0.1:7700
response time: 3.8 ms
token valid: yes (user admin)
```

Check the two lines that matter:

- `status: ok`: `ep` can reach the server.
- `token valid: yes`: you are logged in.

**If you see something else:**

- ``token valid: no (run `ep login`)`` or `token valid: no token`: run `ep login` and paste the
  token again.
- `cannot reach server at ...`: the server is not running. Go back to step 4.

You can close the first PowerShell window now. Make sure the token is saved in your password
manager first.

> ✅ **Step 6 done. The client is set up and checked. You are 75% done.**

---

## Part 4. `ep load` setup

`ep load` puts your secrets into the PowerShell window you are working in, as environment
variables. For that, PowerShell needs one extra line in its startup file (your *profile*). You add
it once.

### Step 7. Add the `ep` line to your PowerShell profile

Paste these two lines and press Enter:

```powershell
if (-not (Test-Path $PROFILE)) { New-Item -ItemType File -Path $PROFILE -Force | Out-Null }
if (-not (Select-String -Path $PROFILE -Pattern 'ep shell init' -Quiet)) { Add-Content -Path $PROFILE -Value 'Invoke-Expression (& ep shell init powershell | Out-String)' }
```

They print nothing. The first line creates your profile if you do not have one. The second line
adds the `ep` line, only if it is not there yet. Running them twice is safe, and they never
delete anything already in your profile.

To see that the line is there, run:

```powershell
Get-Content $PROFILE
```

**You should see** this line (maybe with other lines that were already there):

```text
Invoke-Expression (& ep shell init powershell | Out-String)
```

If you use both **Windows PowerShell** (blue window) and **PowerShell 7** (black window, `pwsh`),
each has its own profile. Do step 7 in each of them.

> ✅ **Step 7 done. You are 90% done.**

### Step 8. Check that `ep load` works

**Close the window and open a new PowerShell window.** The profile only runs when a window opens.

If the new window shows a red error with `running scripts is disabled on this system`,
PowerShell blocked your profile. Run this once, answer `Y` if it asks, then close the window and
open a new one:

```powershell
Set-ExecutionPolicy -Scope CurrentUser RemoteSigned
```

In the new window, store a test secret and load it:

```powershell
ep secret set TEST_SECRET hello-envpin --tag test
ep load --tag test
$env:TEST_SECRET
```

**You should see:**

```text
Created secret "TEST_SECRET" (version 1) in workspace "default".
Loaded 1 secret from workspace "default".
hello-envpin
```

The last line proves it: the secret is now set in this window. Clean up the test:

```powershell
ep unload
ep secret delete TEST_SECRET
```

`ep secret delete` asks before it deletes anything. Type `y` and press Enter:

```text
Unloaded 1 secret.
Delete "TEST_SECRET" from workspace "default"? [y/N]: y
Deleted "TEST_SECRET" from workspace "default".
```

Pressing Enter without typing `y` keeps the secret.

**If you see something else:**

- ``Error: `ep load` needs the ep shell hook, and it is not active in this shell``: the line from
  step 7 did not run. Check that you opened a **new** window, that there was no red error when it
  opened, and that `Get-Content $PROFILE` shows the line.

> 🎉 **Step 8 done. You are 100% done. envpin is installed, checked and ready to use.**

---

## What next

| To do this | Run |
| --- | --- |
| Store a real secret (asks for the value, hidden) | `ep secret set DB_PASSWORD --tag backend` |
| Bring in an existing `.env` file | `ep import .env --tag backend` |
| List your secrets (values masked) | `ep show` |
| Load secrets into this window | `ep load --tag backend` |
| Run one command with secrets, without loading them | `ep run --tag backend -- npm test` |
| Upgrade to a newer version (with backup and rollback) | `ep upgrade` |
| Remove envpin, keep the data | `ep uninstall` |
| Remove envpin and delete all data | `ep uninstall --purge` |

**A server on another machine?** Skip part 2. In step 5, type that machine's address and port
instead of pressing Enter, and paste a token that its admin gave you.

More: [command reference](cli.md), [full install guide](install.md).
