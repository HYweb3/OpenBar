## Why

<!-- Link the issue (e.g. Fixes #12) and state the user-visible problem or goal in 1-2 sentences. -->

## Changes

- 

## Verification

- [ ] `cd work && go vet ./...`
- [ ] `cd work && go test -count=1 ./...` (includes `TestEnglishShowsNoChinese` and `TestLicensesHaveEveryModule`)
- [ ] Added or updated offline tests (`ui.Tester` / `pine` / `market`) covering the change
- [ ] If user-visible Chinese text was added, added English translations in `work/lang/en.go`
- [ ] If `work/go.mod` changed, ran `go run tools/licenses.go`
