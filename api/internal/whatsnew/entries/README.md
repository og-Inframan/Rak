# What's new

Each file here, but this one, is one line of RAK's "what's new": something a
customer can do now that they could not before, in their words. The release
that first brings a line tells every customer, once, by email and on WhatsApp
(api/internal/whatsnew): a later release tells only the lines it adds, and a
release that adds none tells nothing.

A customer-facing pull request adds its own file:

    api/internal/whatsnew/entries/<id>.txt

holding the one line, for example `custom-domain.txt`:

    Use your own domain for your app.

- The file's name is the entry's ID, which never changes: lower-case letters,
  digits and hyphens, 2 to 63 of them, a letter or digit first. An ID told
  once is never told again, whatever its line says later.
- The line is one sentence, 3 to 200 characters, as a customer reads it, in
  their words, not RAK's own (no pull request, build or release). Lines
  starting with `#` are comments, and blank lines are passed over.
- A file per entry, so pull requests never touch one another's.
- The lines of one release are listed in the order of their IDs.

`go test ./internal/whatsnew/` checks every file here.
