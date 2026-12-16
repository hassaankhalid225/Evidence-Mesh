"""Validate Atom and RSS files offline with the W3C Feed Validation Service's own code.

The W3C Feed Validation Service (https://validator.w3.org/feed/) is the open-source project
https://github.com/w3c/feedvalidator (MIT-style licence). Its Python package `feedvalidator`
validates a feed given as a stream; this driver calls it the way the project's own command-line
demo (src/demo.py) does, but on local files and without network access:

    python3 -I w3c_feedvalidator.py SRC_DIR [--allow=WARNING...] FILE=CONTENT_TYPE=SELF_URL...

SRC_DIR is a checkout of the feedvalidator repository. CONTENT_TYPE is the media type the file
would be served with; SELF_URL is the address it would be published at (the base for relative
links and the self-link check). Events are filtered with the "AA" compatibility level, which the
demo describes as "mimics online validator": errors ("must") and warnings ("should"). Any error
fails the file. Any warning fails it too (the online service reports a feed with warnings as valid
"but ... could be improved"), unless its class is named with --allow: the caller must say why
that warning does not apply (scripts/feedvalidate.sh does). Allowed warnings are still printed.

Exit status: 0 when every file has no errors and no warnings, 1 otherwise, 2 on usage errors.
"""

import os
import sys


def main(argv):
    if len(argv) < 3:
        print(__doc__, file=sys.stderr)
        return 2
    sys.path.insert(0, os.path.join(os.path.abspath(argv[1]), "src"))
    import feedvalidator  # noqa: E402  (from the checkout given on the command line)
    from feedvalidator import compatibility  # noqa: E402
    from feedvalidator.formatter.text_plain import Formatter  # noqa: E402
    from feedvalidator.logging import (  # noqa: E402
        TYPE_ATOM,
        TYPE_RSS1,
        TYPE_RSS2,
        Error,
        ValidationFailure,
    )

    allowed = {a[len("--allow="):] for a in argv[2:] if a.startswith("--allow=")}
    files = [a for a in argv[2:] if not a.startswith("--allow=")]
    if not files:
        print(__doc__, file=sys.stderr)
        return 2
    failed = 0
    for arg in files:
        try:
            path, content_type, base = arg.split("=", 2)
        except ValueError:
            print("bad argument (want FILE=CONTENT_TYPE=SELF_URL): " + arg, file=sys.stderr)
            return 2
        with open(path, "rb") as f:
            try:
                result = feedvalidator.validateStream(
                    f, firstOccurrenceOnly=0, contentType=content_type, base=base
                )
                events, feed_type = result["loggedEvents"], result["feedType"]
            except ValidationFailure as vf:
                events, feed_type = [vf.event], None
        events = compatibility.AA(events)
        errors = [e for e in events if isinstance(e, Error)]
        warnings = [e for e in events if not isinstance(e, Error)]
        blocking = errors + [e for e in warnings if type(e).__name__ not in allowed]
        kind = {TYPE_RSS1: "RSS 1.0", TYPE_RSS2: "RSS 2.0", TYPE_ATOM: "Atom 1.0"}.get(
            feed_type, "type %r" % (feed_type,)
        )
        if blocking:
            failed += 1
            print(
                "FAIL %s (%s): %d error(s), %d warning(s)"
                % (path, kind, len(errors), len(warnings))
            )
        else:
            print(
                "PASS %s (%s): no errors, %d warning(s)%s"
                % (path, kind, len(warnings), " (allowed: see below)" if warnings else "")
            )
        for line, event in zip(Formatter(events), events):
            is_blocking = any(event is b for b in blocking)
            allowed_note = "" if is_blocking else " [allowed warning %s]" % type(event).__name__
            print("  " + line + allowed_note)
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
