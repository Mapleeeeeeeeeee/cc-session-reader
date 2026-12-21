# ADR-011：從根因修復 `AskUserQuestion` 人類決策遺失與工具索引失真

**狀態**：已實作。

## 背景與問題發現

在 `cc-session-eval` 對 15 場真實 session 進行跨三代模型與 150 題五面向盲測後，定位出數處結構性資訊遺失，其共同原因並非「摘要字數不夠多」，而是兩類機制缺陷：

1. **`AskUserQuestion` 回答依賴固定英文前綴字串猜測**：`claudecodec` 原本僅比對 `"User has answered your questions:"` 與 `"Your questions have been answered:"`。但本機歷史掃描（1,015 筆已回答案例）與 Claude Code binary 實測顯示，只要使用者點選自訂輸入（Other）、填寫 `notes` 或略過某題，Claude Code 就會改用 `"The user answered: ..."`（342 筆）；直接輸入自由文字則為 `"The user responded: ..."`。這些記錄被當成一般 `ToolResult` 並在 80 字元截斷，導致後面幾題的人類規則整段消失（如 `6e9866e0`、`9984c582`）。此外，32 場壓縮前 `AskUserQuestion` 中有 6 場助理未用散文重述便直接呼叫工具或下一輪提問，因此不能靠助理散文替代保留。
2. **「目錄索引」被砍到失去索引作用**：`cc-session` 採「`read` 當目錄索引 ＋ `expand` 按需展開」兩段式架構，但三個位置讓索引本身失去指向性：
   - `Bash` 有 `description` 時，`commandVerb` 僅保留第一個非前導指令的前兩詞（上限 30 字元），導致複合指令（如 `pwd && git log ... && cat .../.port-registry`）只顯示 `| pwd`，讀者甚至不知道該 `expand` 哪一個 `#tool-id`。
   - `CleanPath` 對工作目錄外路徑一律砍成末兩段，使跨 repo 檔案失去專案根目錄名稱。
   - 同步 `ToolAgent` 成功回傳被 `Summary()` 直接清空為 `""`，而單行成功 Bash 摘要上限 80 字元在實測 33,983 次成功呼叫中約截斷 25% 的第一行（`p75 = 72`、`p90 = 140` 字元）。

## 決定：修補識別與索引根因，不對成功 Bash 輸出做無差別展開

本 ADR 明確拒絕「將幾百字元或幾十行以內的成功 Bash 輸出全部展開」以及「列舉雜訊黑名單」的做法，維持 `read` 為輕量目錄、詳細工具輸出由 `expand` 按需展開的邊界，並實作四項根因修改：

1. **以 `tool_use_id` 與結構化欄位識別 `AskUserQuestion` 並合併去重**：
   - `claudecodec` 透過 `tool_use_id` 關聯 `AskUserQuestion`，優先解析 `toolUseResult` 結構化 JSON（`questions`、`answers`、`annotations.notes`），同時保留 `"The user answered:"` 與 `"The user responded:"` 文字解析備案；拒答或 `<tool_use_error>` 則維持工具結果，不誤標為人類回答。
   - 輸出剝除前後英文提醒套話，轉為 `Q1: <問題> -> <回答> (note: <備註>)`，並由 `formatter` 將緊鄰上方的助手 `[AskUserQuestion#id]` 行收斂為 `(answered below)`，消除問題重複與跨行對照成本。
2. **修復 `Bash` 與 `CleanPath` 目錄索引**：
   - `summarizer` 改以引號感知（不切斷 `"a\|b"` 正規表達式）解析管線與串接片段，跳過 `cd`/`echo`/單獨 `pwd` 等前導指令，對 `/Users/...` 參數套用 `CleanPath` 後保留最多 100 字元指令索引。
   - `CleanPath` 對 `cwd` 以外的路徑保留 `$HOME/Desktop/<repo>` 或 `$HOME/<dir>` 起頭（過深時採 `<repo>/…/<last-2>`），其餘路徑保留末三段。
3. **單行摘要對齊 200 字元與同步 `ToolAgent` 摘要**：
   - `successExcerptMaxRunes` 由 80 放寬至 200（對齊 `failureExcerptMaxRunes`）；實測全部 33,983 次成功 Bash 僅由佔原始 Bash 2.96% 增至 3.93%，覆蓋超過 90% 的完整第一行，且不展開任何多行輸出。
   - `ToolAgent` 成功回傳僅略過 `"Spawned successfully."` 與 `"Async agent launched successfully."` 非同步啟動確認，同步回傳保留最多 200 字元第一行摘要。
4. **失敗輸出落實 ADR-004**：
   - 非 `-verbose-bash` 模式下，僅對明確失敗（`!Success`）的 `Bash` 依 ADR-004 套用 1,500 字元保留預算（超過時取頭尾）。

## 實測成本驗證（13 場非 `e2b` 真實 session，Anthropic `claude-opus-5-5` `count_tokens` API）

- `Raw` 總計 2,802,924 tokens；修前 `cc-session` 總計 762,215 tokens（佔 Raw 27.2%）；套用本 ADR 與 ADR-004 後總計 835,335 tokens（佔 Raw 29.8%）。
- 整體僅增加原始對話的 2.6 個百分點（平均每場 +5,625 tokens），總壓縮節省率由 72.8% 微調為 70.2%。
