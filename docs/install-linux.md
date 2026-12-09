# Install envpin on Linux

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

**What you need:** a 64-bit Linux (x86_64 or arm64, for example Ubuntu, Debian, Fedora), with
`curl` and `tar` (almost every system has them). You do **not** need root, and you do not need
`sudo` anywhere in this guide. This works the same in WSL on Windows.

**How to open a terminal:** on most desktops press **Ctrl + Alt + T**, or open your apps menu and
search for `Terminal`. On a server, you are already in a terminal after you log in with `ssh`. In
this guide, "open a new terminal" means: open a fresh terminal window or tab (or log in with
`ssh` again).

---

## Part 1. Install the program

### Step 1. Install `ep`

Open a terminal and paste this line, then press Enter:

```sh
curl -fsSL https://raw.githubusercontent.com/kernelv5/envpin/main/scripts/install.sh | sh
```

**You should see**, among other lines:

```text
SHA-256 checksum OK.

envpin v1.3.0 installed to /home/<you>/.local/bin/ep
```

**Then look for a line that starts with `IMPORTANT:`.** If the folder `~/.local/bin` is not on
your PATH yet, you see this:

```text
IMPORTANT: /home/<you>/.local/bin is not on your PATH, so "ep" will not find this copy yet.
Run this line once to fix it (it adds the folder to ~/.bashrc only if it is missing),
then open a new terminal:
  grep -qs '/home/<you>/.local/bin' ~/.bashrc || echo 'export PATH="/home/<you>/.local/bin:$PATH"' >> ~/.bashrc
```

If you see it, **copy the line under it (the one that starts with `grep`) from your own
terminal** and run it. It prints nothing. Running it twice is safe. If you do not see it, the
folder is already on your PATH and there is nothing to do.

If you see `IMPORTANT: another copy of ep is on your PATH`, an older `ep` is installed somewhere
else. Delete it with the `rm` line the installer prints, so it cannot run instead of the new one.

**If you see something else:**

- `curl: command not found`: install curl first, for example `sudo apt install curl` (Ubuntu,
  Debian) or `sudo dnf install curl` (Fedora), then run the line again.
- `curl: (6) Could not resolve host` or another `curl:` error: check your internet connection and
  run the line again.
- `SHA-256 mismatch`: the download was damaged. Run the line again. If it keeps happening, do not
  use the file, and [open an issue](https://github.com/kernelv5/envpin/issues).

> ✅ **Step 1 done. You are 10% done.**

### Step 2. Check that `ep` is installed properly

**Close this terminal and open a new one.** This is required: the terminal you used in step 1
does not know about the new program yet.

In the new terminal, run:

```sh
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

- `ep: command not found`: the folder is not on your PATH yet. Go back to step 1 and run the
  `grep ...` line from the `IMPORTANT:` message, then open a new terminal.
- `This ep:` shows an older version: an older copy of `ep` is found first. Run `which -a ep` to
  see where the copies are, and delete the one that is not `/home/<you>/.local/bin/ep`.

> ✅ **Step 2 done. The program is installed. You are 20% done.**

---

## Part 2. Server setup

The server keeps your secrets, encrypted, on this computer. You set it up once.

### Step 3. Start the server

In the same terminal, run:

```sh
ep server install
```

**You should see:**

```text
envpin is installed and running.

  Address:     http://127.0.0.1:7700  (the web UI is at the same address)
  Auto-start:  systemd user service
  Data:        /home/<you>/.envpin/data

Your admin credentials. Save them in a password manager:
  Admin token:   epk_...
  Web UI login:  admin / ...
  They are also in /home/<you>/.envpin/data/admin-token.txt
  Delete that file once you have saved them.
```

**Now, before you go on:**

1. Copy the **Admin token** (the whole value that starts with `epk_`) and the **Web UI login**
   password into a password manager. You need the token in step 5.
2. Keep this terminal open until you finish step 5, so you can copy the token from it.

**If you see something else:**

- `Admin credentials: created earlier` instead of a token: a server was set up on this computer
  before, and its token was shown then. If you do not have it any more, run
  `ep server reset-admin` to get a new one.
- An error that mentions `systemctl` or `systemd`: this system has no systemd (some containers
  and minimal systems). Run the server in its own terminal instead, and leave that terminal open:
  `ep server run`. It prints the admin token the first time. Then go on with step 5 in a second
  terminal. (`ep server status` in step 4 then shows `Auto-start: not installed`; that is
  expected here.)
- Any other error: go on with step 4 anyway. `ep server status` shows what is wrong. If the error
  mentions the port, another program uses port 7700; see the [full install guide](install.md)
  to choose another port.

> ✅ **Step 3 done. The server is running. You are 35% done.**

### Step 4. Check the server setup

Run:

```sh
ep server status
```

**You should see:**

```text
Server:      running, envpin 1.3.0 (api v1)
Auto-start:  yes, systemd user service
Address:     http://127.0.0.1:7700  (the web UI is at the same address)
...
Everything is set up. Lost the admin credentials? Run: ep server reset-admin
```

Check the two lines that matter:

- `Server: running`: the server works now.
- `Auto-start: yes, systemd user service`: it starts by itself every time you log in. You never
  need to start it by hand or keep a terminal open for it.

**On a server you log in to with `ssh`**, systemd stops your user services when you log out. To
keep envpin running after you log out, and to start it when the machine boots, run this once
(it may ask for your password):

```sh
loginctl enable-linger $USER
```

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

**Open a second terminal** (keep the first one open so you can copy the token). In the second
terminal, run:

```sh
ep configure
```

It asks three questions. Answer them like this:

| It asks | You do |
| --- | --- |
| `Server host [127.0.0.1]:` | Press **Enter** |
| `Server port [7700]:` | Press **Enter** |
| `Token:` | Paste the admin token from step 3 (**Ctrl + Shift + V** in most terminals), then press **Enter** |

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

```sh
ep ping
```

**You should see:**

```text
status: ok
server: http://127.0.0.1:7700
response time: 2.7 ms
token valid: yes (user admin)
```

Check the two lines that matter:

- `status: ok`: `ep` can reach the server.
- `token valid: yes`: you are logged in.

**If you see something else:**

- ``token valid: no (run `ep login`)`` or `token valid: no token`: run `ep login` and paste the
  token again.
- `cannot reach server at ...`: the server is not running. Go back to step 4.

You can close the first terminal now. Make sure the token is saved in your password manager
first.

> ✅ **Step 6 done. The client is set up and checked. You are 75% done.**

---

## Part 4. `ep load` setup

`ep load` puts your secrets into the terminal you are working in, as environment variables. For
that, your shell needs one extra line in its startup file. You add it once.

### Step 7. Add the `ep` line to your shell's startup file

First find out which shell you use. Run:

```sh
echo $0
```

It prints `bash` or `-bash` on most Linux systems. If you changed your shell to zsh, it prints
`zsh` or `-zsh`.

Then run the **one** line that matches. It prints nothing. It adds the `ep` line only if it is not
there yet, so running it twice is safe, and it never deletes anything already in the file.

**bash** (you saw `bash` or `-bash`):

```sh
grep -qs 'ep shell init' ~/.bashrc || echo 'eval "$(ep shell init bash)"' >> ~/.bashrc
```

**zsh** (you saw `zsh` or `-zsh`):

```sh
grep -qs 'ep shell init' ~/.zshrc || echo 'eval "$(ep shell init zsh)"' >> ~/.zshrc
```

To see that the line is there, run (use `~/.zshrc` instead if you use zsh):

```sh
grep 'ep shell init' ~/.bashrc
```

**You should see:**

```text
eval "$(ep shell init bash)"
```

> ✅ **Step 7 done. You are 90% done.**

### Step 8. Check that `ep load` works

**Close the terminal and open a new one.** The startup file only runs when a terminal opens.

In the new terminal, store a test secret and load it:

```sh
ep secret set TEST_SECRET hello-envpin --tag test
ep load --tag test
echo $TEST_SECRET
```

**You should see:**

```text
Created secret "TEST_SECRET" (version 1) in workspace "default".
Loaded 1 secret from workspace "default".
hello-envpin
```

The last line proves it: the secret is now set in this terminal. Clean up the test:

```sh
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
  step 7 did not run. Check that you opened a **new** terminal, that you ran the line for the
  shell that `echo $0` printed, and that the `grep` check in step 7 shows the line.

> 🎉 **Step 8 done. You are 100% done. envpin is installed, checked and ready to use.**

---

## What next

| To do this | Run |
| --- | --- |
| Store a real secret (asks for the value, hidden) | `ep secret set DB_PASSWORD --tag backend` |
| Bring in an existing `.env` file | `ep import .env --tag backend` |
| List your secrets (values masked) | `ep show` |
| Load secrets into this terminal | `ep load --tag backend` |
| Run one command with secrets, without loading them | `ep run --tag backend -- npm test` |
| Upgrade to a newer version (with backup and rollback) | `ep upgrade` |
| Remove envpin, keep the data | `ep uninstall` |
| Remove envpin and delete all data | `ep uninstall --purge` |

**A server on another machine?** Skip part 2. In step 5, type that machine's address and port
instead of pressing Enter, and paste a token that its admin gave you.

More: [command reference](cli.md), [full install guide](install.md).
