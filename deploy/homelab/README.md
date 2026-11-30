# People-search step on a home machine

People-search sites (Spokeo, TruePeopleSearch and the rest) ignore emailed requests and
block cloud servers, so this step runs from a machine on your home connection.

## Set up (once)

1. Install Chrome or Chromium and Go 1.24+, then build:
   `git clone … /opt/eraser && cd /opt/eraser && go build -o eraser ./cmd/eraser`
2. Copy `deploy/homelab/config.example.yaml` to `~/.eraser/config.yaml`, fill it in,
   `chmod 600` it.
3. Read what each site would be sent: `./eraser people-search plan`.
   Then set `people_search.enabled: true`.
4. First check: `./eraser people-search scan`, then `./eraser people-search status`.
5. Monthly: copy the two unit files to `/etc/systemd/system/`, adjust `User=` and paths,
   then `systemctl enable --now eraser-people-search.timer`.

## Taking listings down

- `./eraser people-search remove --visible` on a computer with a screen opens each listed
  site's removal page with only the allowed fields filled. You clear the CAPTCHA, check the
  form, press the site's own button, and type `d`.
- Or use the links in the monthly report by hand, then `./eraser people-search done <site>`.
- Either way, the next monthly check confirms the listing is gone. A site stays in the
  report until it is, and comes back as "new" if a listing reappears.

## Only you can do

- **PeopleConnect** (Intelius, TruthFinder, Instant Checkmate and four more): the
  suppression portal sends you a code.
- **Whitepages**: verifies with an automated phone call.
