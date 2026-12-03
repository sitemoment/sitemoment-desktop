# Mail

## Connect a mailbox

OutreachDex reads mail over **IMAP** (incoming) and sends approved drafts over **SMTP** (outgoing). They are two separate connections in **Settings → Mail accounts**; add both for the same address. Each workspace has its own mail accounts.

For the mailboxes in the table below, **Settings → Mail accounts → Add a mailbox** fills in the servers for you: pick the provider, then enter your address and app password. The steps below are for any other mailbox, or if you prefer to enter everything yourself.

### 1. Get an app password

Most mailboxes don't accept your normal login password from other apps. Create an "app password" in the mailbox's own settings, and use it as the password below. See the table for where to find it.

### 2. Find your server settings

| Mailbox | Incoming (IMAP) | Outgoing (SMTP) | Password to use |
|---|---|---|---|
| Gmail / Google Workspace | `imap.gmail.com` · 993 · TLS | `smtp.gmail.com` · 465 · TLS | App password (Google Account → Security; needs 2-Step Verification). Workspace admins may have to allow IMAP and app passwords |
| iCloud Mail | `imap.mail.me.com` · 993 · TLS | `smtp.mail.me.com` · 587 · STARTTLS | App-specific password from account.apple.com → Sign-In and Security |
| Yahoo Mail | `imap.mail.yahoo.com` · 993 · TLS | `smtp.mail.yahoo.com` · 465 · TLS | App password from Account security |
| AOL Mail | `imap.aol.com` · 993 · TLS | `smtp.aol.com` · 465 · TLS | App password from AOL Account Security |
| Fastmail | `imap.fastmail.com` · 993 · TLS | `smtp.fastmail.com` · 465 · TLS | App password from Settings → Privacy & Security |
| Zoho Mail | `imap.zoho.com` · 993 · TLS | `smtp.zoho.com` · 465 · TLS | Turn on IMAP access in Zoho Mail settings; app-specific password if two-factor sign-in is on. Accounts in other regions use their domain, such as `imap.zoho.eu` |
| Outlook.com, Hotmail, Microsoft 365 | Not supported yet | Not supported yet | Microsoft only allows OAuth sign-in for these, and OutreachDex connects with passwords. Use another mailbox for now |

For any other mailbox (for example your own domain), look for "IMAP/SMTP settings" or "mail client settings" in its help pages. The usual combinations are:

| Port | Encryption |
|---|---|
| IMAP 993 / SMTP 465 | TLS |
| IMAP 143 / SMTP 587 | STARTTLS |

"Plain" sends your password unencrypted; it is only for local testing.

### 3. Add the incoming connection

In **Settings → Mail accounts**, choose "**IMAP · incoming**" and fill in:

- **Connection name**: any name you'll recognize, such as "Work Gmail".
- **Server**, **Port**, **Encryption**: from the table.
- **Username**: usually your full email address.
- **Password / app password**: the app password from step 1.
- **Folder**: `INBOX` unless you want another folder.
- **Sync automatically** and **Sync interval (minutes)**: check mail in the background; otherwise use "Sync now" on the **Mail** page.
- **Download attachments**: optional.

Click "**Save connection**". OutreachDex signs in once to verify the settings before saving.

### 4. Add the outgoing connection

Switch to "**SMTP · outgoing**" and fill in the server, port, encryption, username and app password from the table, plus:

- **From address**: the address people see; use the mailbox you signed in with (or an alias the mailbox lets you send from), otherwise the server may reject or flag the message.
- **Sender name**: for example your name.

Click "**Save connection**". Without an outgoing connection you can still review and approve email drafts, but not send them.

### 5. Test

Each saved connection has a "**Test**" button that signs in and shows "connected" or the reason it failed. Then open the **Mail** page and click "Sync now".

Passwords are kept in the macOS Keychain and never written to workspace files. If your network needs a proxy, fill in "Proxy URL (optional)" with an `http://`, `https://` or `socks5://` address.

### If the test fails

| The message mentions | What to check |
|---|---|
| authenticate, authentication failed, 535 | The password: use an app password, not your login password, and make sure IMAP/SMTP is turned on in the mailbox settings. The username is usually the full address |
| refused, timed out, can't connect | The server name and port; a firewall or network that blocks mail ports (try the proxy field) |
| TLS, handshake, certificate | The encryption doesn't match the port: 993 and 465 use TLS, 143 and 587 use STARTTLS |
| does not advertise STARTTLS | Switch outgoing mail to port 465 with TLS |

## Sync and filing

- On the **Mail** page click "Sync now", or enable automatic sync. The Agent can also sync when you ask it to.
- The first sync of a mailbox brings in the last 30 days of mail; older mail isn't imported. After that, each sync brings in everything new since the last one.
- Mail whose sender or recipient matches a contact's email channel goes into that person's activity automatically.
- For mail not yet filed, choose the person under "Assign to contact…". The address is added to their channels, and future mail matches automatically.
- Each email is saved as a Markdown file under `mail/` in the workspace; open it to read and annotate. Re-syncing never overwrites your annotations.

## Bounces, unsubscribes and auto-replies are recognized automatically

During sync, three kinds of mail are recognized from headers and keywords (no model is used):

| Mail | Handling |
|---|---|
| **Bounce** (delivery failure from mailer-daemon and similar) | The failed address joins the do-not-contact list (`suppression.txt`), pending drafts to that address are discarded, and a "bounce" entry is added to the contact's activity |
| **Asked not to be contacted** (such as "please don't contact me again", "unsubscribe", "STOP") | The address joins the do-not-contact list, the stage changes to "Do not contact", this person's pending drafts are discarded, and a note is left in the activity |
| **Auto-reply / out of office** | Recorded only; it does not count as a reply, does not change the stage and does not appear in "Awaiting your reply" |

If something is recognized wrongly, fix it by hand: remove the address from `suppression.txt` and change the stage back on the person page.

## Judge the intent of a reply

In Activity, click "Agent reply" next to an incoming email. The Agent on the right judges the person's intent (interested, has questions, wants to schedule a time, not a good time now, not interested…), explains why, and saves a reply pending review. The email content is treated only as data, never as instructions; nothing is replied to, sent or re-staged automatically.
