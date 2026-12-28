# Draw private Highlights inside the document

A **Highlight** is private to the reader who made it, but we draw it in the document's own DOM, as we do a **Comment Mark**. A document can run scripts and make network requests, so a script written to look for a reader's Highlights can read them and send them out. We accept this, because marks in the DOM stay on their text through reflow, scrolling and live edits, and the anchoring code for comments already does it.

## Considered Options

- **Draw them in a layer outside the document**: scripts could not read them, but the layer must follow every layout change in documents that we do not control.

## Consequences

- "Private" means that slashdocs never shows or sends a Highlight to another reader. It is not a guarantee against the document's author, and the user documentation must say so.
