# Pip, the sandbox-bench mascot

<p align="center">
<img src="pip-happy.png" alt="Pip: a gold stopwatch with a cream face, teal feet and a red second hand, standing on a sand pile" width="128">
<img src="pip-racing.png" alt="Pip with speed lines" width="128">
<img src="pip-sleeping.png" alt="Pip asleep, with two Zs" width="128">
</p>

Pip is a stopwatch with feet who lives in a sandbox. Every time a sandbox starts, Pip clicks its crown and counts from zero until the sandbox answers. The red second hand doubles as its tuft. Pip is named after "the pips", the beeps of a radio time signal.

| Pose | File | Use |
|---|---|---|
| Happy | `pip-happy.png` | The main picture. |
| Racing | `pip-racing.png` | Cold starts and latency results. |
| Sleeping | `pip-sleeping.png` | Idle sandboxes and density results. |
| Icon | `pip-icon-64.png` | Avatars and favicons. |

## How it is made

Pip is drawn in code on a 32×32 grid, from a palette of eleven colors plus transparent, and scaled up with no smoothing. To change Pip, edit [`tools/pip/main.go`](tools/pip/main.go), then regenerate the PNGs (macOS host or Linux, no root):

```sh
go run ./mascot/tools/pip -out mascot
go test ./mascot/...
```

The test fails if any pixel falls outside the palette.
