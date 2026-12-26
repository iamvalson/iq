# IQ

[![CI](https://github.com/iamvalson/iq/actions/workflows/ci.yml/badge.svg)](https://github.com/iamvalson/iq/actions/workflows/ci.yml)

IQ is a teacher that lives in your terminal. It reads where you are now, writes one path to where you want to be, and then tells you what to learn and build each day. All the thinking is done by your own [Claude Code](https://code.claude.com/docs/en/setup).

```text
("\ Good morning  Monday, day 12

  Today you build something that knows when a website is down.

  Learn  What "up" means (25 min)
  Build  50 min
  A small tool that checks three websites.

  Done when
  1  It prints UP or DOWN for each site
  2  It gives up on a site after 3 seconds
  3  It closes every response
```

## Why

Roadmap sites list everything and never say what to do this morning. AI chats ask so many questions that you forget what you came to build. IQ gives you the task first. You ask the questions, and every answer ends with the step to go back to.

## Install

You need [Go](https://go.dev/dl/) 1.27 or newer, and [Claude Code](https://code.claude.com/docs/en/setup) signed in to a plan that includes it.

```sh
go install github.com/iamvalson/iq/cmd/iq@latest
iq doctor
iq
```

The first run asks for your goal, resume, LinkedIn PDF, GitHub username, daily time and projects folder. Only the goal, time and folder are needed, and they already have default answers.

## A day with IQ

1. **Learn.** A short explanation, a video and a page of official documentation.
2. **Build.** A few steps to follow in your own editor. Type `hint` when you are stuck. Hints get bigger each time.
3. **Check.** IQ runs your code if you allow it, reads your files, and marks each "done when" line with the file and line of any problem.

When everything passes, IQ updates its notes about you and prepares the next lesson. That lesson then opens instantly, even without internet.

| Command | What it does |
| --- | --- |
| `iq` | Start or continue today's lesson |
| `iq path` | Show your whole path |
| `iq notes` | Show what IQ remembers about you, and where to correct it |
| `iq setup` | Change your goal, files or daily time |
| `iq doctor` | Check that everything works |

## Rules kept by the code

Some promises are too important to leave to a prompt, so the program enforces them:

- **One question at most** in anything IQ says. Extra ones are removed as the answer arrives.
- **The "done when" list never changes** after a lesson is written. A line without a clear pass counts as not passed.
- **Dead links are dropped.** Every video and page is opened before you see it.
- **You always return to your step** after asking something.

## Your data

- Everything IQ knows about you is in `~/.iq` on your computer, as files you can read, edit or delete.
- What Claude needs for an answer is sent through your own Claude Code: your notes, the lesson, and the files in that lesson's folder. During setup, your resume, LinkedIn PDF and public GitHub repository list are sent too.
- IQ reads only the current lesson's folder. It never opens files such as `.env` or private keys, and it hides text that looks like a key.
- Claude gets no tool that can change files or run commands. IQ shows you a lesson's command and asks before running it.
- API keys in your environment are not passed to Claude Code, so IQ uses your Claude plan and cannot create a separate API bill.

Set `IQ_HOME` to use a different folder, or `IQ_MODEL` to use a different Claude model. The default is `sonnet`.

## Work on IQ

```sh
go test ./...
go run ./cmd/iq
```

| Folder | Job |
| --- | --- |
| `cmd/iq` | The command and everything that touches the operating system |
| `internal/app` | The flow of the day |
| `internal/teacher` | IQ's personality, prompts and rules |
| `internal/claude` | Talks to Claude Code |
| `internal/sources` | Reads project files, GitHub and links |
| `internal/store` | Saves everything as plain files |
| `internal/ui` | Draws in the terminal |

The tests use a pretend Claude, so they are free and work offline.

## What comes next

1. **The teacher**, in a terminal. This is where IQ is now.
2. **The island**: a small window at the top of the screen that opens with Windows, built with [Wails](https://wails.io).
3. **The buddy**: points at things on your screen and draws.
4. **The voice.**

## License

[MIT](LICENSE)
