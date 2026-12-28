# How PulseCLI works

The engine maintains one clock for local observations. A log's optional original timestamp is displayed separately. An old timestamp or a delayed collector cannot move the rewind cursor backwards.

```mermaid
flowchart TD
    Settings["Validated configuration"] --> Poll["Independent polling loops"]
    Settings --> Follow["File and Docker streams"]
    Poll --> Data["Reading queue"]
    Follow --> Filter["Limit and sanitize lines"]
    Filter --> Logs["Log queue with loss counter"]
    Data --> Engine["Single state owner"]
    Logs --> Engine
    Engine --> Samples["60 seconds of frames"]
    Engine --> Evidence["Events and incidents"]
    Samples --> View["Time-selected snapshot"]
    Evidence --> View
    View --> UI["Terminal interface"]
    View --> JSON["One-shot diagnosis"]
    View --> Alerts["Local JSON alerts"]
    View --> Protect["Omit application text"]
    Protect --> Save["Optional SQLite recording"]
    Save --> Replay["Offline replay"]
    Save --> Report["Distinct observation counts"]
```
