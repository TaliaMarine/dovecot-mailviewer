# Search quality questions

The quality gate of docs/spec/05 §8: 30 to 50 real questions from your own archive, each with the message that should
answer it. Search passes when the wanted message is in the top 10, within 3 seconds, for at least 90% of the questions.

**Your questions are private.** `questions.yaml` and `results.txt` are ignored by git and read only from this folder.
`example.yaml` shows the format with made-up messages.

## Writing a question

```yaml
questions:
  - id: ghent-invoice                        # a short name, used in the report
    question: "the Ghent invoice from March" # in your words; for you, the search does not read it
    query: "ghent invoice after:2025-03-01"  # what you would type in the search box
    filters: true                            # true if you had to use an operator (from:, after:, in:, has:) to find it
    expect:
      - "mid:5f2c1e@billing.example.test"    # the stable key of the message that answers it
```

Any one of the `expect` messages in the top 10 passes the question. `filters` records whether plain words were not
enough: the report says what share of questions needed an operator you had to know.

## Finding a stable key

```
task eval:list -- -user you@example.com -query "ghent invoice"
```

lists the first 20 results of any search with their stable keys; copy the key of the message you meant.

## Running the gate

```
task eval:search -- -user you@example.com
```

It prints the misses first, then recall@10, the times and the share of questions that needed a filter, and it exits with an
error when the gate is not passed. Run it again whenever the planner or the ranking changes.
