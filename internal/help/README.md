# The wiki: a guide for writers

Every feature, explained, with pictures and a search. The website, any Connect server and the self-hosted server serve it at `/help`, from inside the program. The apps have no copy: they link to the wiki on the server they use. There is no build step for the pages: the program reads them when it is first asked for one.

```bash
go run ./internal/help/preview     # http://127.0.0.1:47950/help, reads the pages anew on each reload
go test ./internal/help            # says what is wrong or missing
```

The search field and the pages in a real browser: `node internal/help/browser_test.mjs` (Playwright).

| Where | What |
|---|---|
| `pages/<name>.md` | a page |
| `pages/contents.txt` | all pages in order. A `?` line is one still to be written |
| `pages/words.txt` | words that mean the same to someone who searches |
| `shots/<name>.json` | how to take a picture, and what to mark on it |
| `img/` | the pictures. Made by `shoot.mjs`, never by hand |
| `features.txt` | everything the wiki has to explain, and where it does |

## Add a page

1. Take a `?` line in `contents.txt`. Remove the `?` and the title, so only the name is left.
2. Write `pages/<name>.md`:

   ```
   ---
   title: Get a deleted file back
   about: One or two sentences, shown under the title, in the contents and in the search.
   for: computer, android
   words: undelete, trash, recycle bin, restore a file
   related: drive, share-folder
   ---

   ## Put a file back

   1. Open **Devices** and choose the device.
   2. Choose **Recently deleted**.

      ![What the picture shows, for people who can't see it](trash-list)
   ```

3. In `features.txt`, find the lines that say `later:<name>` and change them to `<name>` or `<name>#heading`. The words after the bar have to be on the page exactly as people see them. That way a search for a message finds its page.
4. Run the test.

`for` is any of `computer`, `android`, `server` (the self-hosted server) and `connect` (one's own Connect server). `words` are what people type who don't know our word for it, phrases included.

### What a page has

What it's for. How to do it, in numbered steps with pictures. **What happens behind it**, in plain words. **Limits**. **If something goes wrong**, as a table of the exact messages and what to do. Related pages. Look at `make-link.md`.

### What you can write

`## Heading` and `### Heading`, paragraphs, `1.` steps, `- ` lists, tables, ` ``` ` blocks, `> ` for a note, `**bold**` for the exact name of a button, `` `code` ``, `[[Ctrl+K]]` for keys, `[words](page)`, `[words](page#heading)`, `[words](#heading)` and `[words](https://…)`. Indent by three spaces what belongs to a step. Anything else is an error, so nothing comes out differently from what you meant.

Write `{app}`, `{connect}` and `{server}` for the names. The product's name may change, and a server can have its own.

### Words

American English, short sentences, "you". No dashes between words, no exclamation marks, no "simply". Be honest about limits. Check each claim against the code or the running app, not against another text. Say "choose" for clicking and tapping.

## Add a picture

Write `shots/<name>.json`, then run:

```bash
node internal/help/shoot.mjs <name>    # also: --all, and --check to see if every target is still there
```

It opens the real app with made-up data, takes the picture in light and dark, for a wide window and a phone, finds what you want to point at, and draws the marks. It needs Playwright with Chromium, and the Inter font so all pictures look alike. If a button is gone, the picture fails. It also saves what the page looked like, and says where.

```json
{
  "open": "#/settings",
  "do": [{ "click": "role=button[name=\"Add folder\"]" }],
  "crop": "dialog", "pad": [24, 56, 24, 56],
  "marks": [
    { "target": ".pick-places", "n": 3 },
    { "target": "role=button[name=\"Add this folder\"]", "label": "Then this" }
  ],
  "narrow": { "pad": [28, 12, 28, 12] }
}
```

| Key | What it does |
|---|---|
| `from` | nothing: the app, on the stand-in server of `web/app/test/_mock.mjs`. `"site"`: the real Connect server. `"account"`: the account page there, of a real device that signed in. `"guest"`: what someone with a link sees, on a real server; `share` has the link's options. `"login"`: a Connect server that takes passwords. `who` is `new` (no login yet), `mara` (she has one) or `google` (an account from Google), `signin` signs in first, and `{reset}` in `open` is a real key for a new password. `"nas"`: a self-hosted server that is its own Connect server, with two people, links and three real devices. `who` is `nobody` (signed out) or `new` (before its first setup), `asking` shows a computer that waits to be let in, and `{signin}` in `open` is the address a new device would open. `"android"`: see below |
| `answer` | for `site` and `nas`: what an address should say about a device there isn't, as `{ "/l/status": { … } }` |
| `scene`, `world`, `devices` | the stand-in's scene (`ready`, `welcome`, `approve`, `check`, `empty`, …), changes to it, and which devices there are |
| `open`, `store` | the address after the server's, and what the app remembered from before |
| `do` | steps: `click`, `hover`, `fill` (`[target, words]`), `press`, `wait`, `scroll`, `world`, `run` (a line of JavaScript), and `files` (`[target, [name, bytes], …]`: a click, and the files the system's window then hands over) |
| `size` | the window. Keep it close to the size of the crop, so nothing gets tiny on the page |
| `crop`, `pad` | one or more targets that have to be in the picture, and the room around them. Marks go into that room |
| `css` | hide or loosen something that is in the way. Never show something that isn't there |
| `narrow` | what is different for phones, or `false` if the wide picture does for both |

A target is a [Playwright selector](https://playwright.dev/docs/other-locators): `role=button[name="Copy link"]`, `text="Ends after"` or CSS. Prefer the first two, because a changed name then fails instead of pointing at something else.

## Mark something

| Key | What it does |
|---|---|
| `n` | a number. It has to be the number of a step next to the picture |
| `label` | a few words in place of a number, for things that aren't a step. Three words are plenty |
| `side` | `left`, `right`, `top` or `bottom`, if the place it finds by itself isn't good |
| `gap` | how far the ring is from its target, 4 if you say nothing |

The script looks for the nearest free place: not on words or pictures, not on anything that is marked, and with a clear way for the arrow. If there is none, it says so. Then give it more room with `pad`, or another `side`. Three marks are plenty for one picture.

The marks are placed on the light picture and count for the dark one too. If the two differ, the script says so. In a small window of the phone app (a dialog, not a sheet) the test can't tell where things are, so leave those without marks.

Look at every picture on the page, wide and narrow, light and dark, before you commit it.

## Pictures from the phone app

The Android tests can leave a screen together with a list of what is on it (`places` in `WikiPlaces.kt`; `wiki("name")` in a test takes it in light and dark):

```bash
cd android && ./gradlew :app:testNetsplineDebugUnitTest --tests '*AccountUiTest*' -Proborazzi.test.record=true --max-workers=2
```

That fills `android/app/build/outputs/roborazzi/netspline`. In the description, `"from": "android"`, `"screen": "account-ask-cover"`, and targets are `text=…`, `desc=…` or `button=…`. `text=` also takes the beginning. `area` crops, as `[x, y, width, height]` in dp. It may reach past the screen, which leaves room for marks beside it.

## What has to be explained

`features_test.go` reads the screens, dialogs, menus, settings, buttons, messages, AI tools, errors, environment variables and addresses from the code. `features.txt` says for each where it is explained, that its page is still to be written, or why it needs none. When something new or a changed message makes the test fail:

```bash
go test ./internal/help -run Features -update
```

This brings the list in line with the code and leaves a `?` where a decision is needed. `HELP_COMPLETE=1 go test ./internal/help -run Features` fails as long as anything is still `later:`.

## Still to be written

The `?` lines in `contents.txt`. There are none now.
