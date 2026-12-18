# Reading a symbol’s call graph

Select an indexed definition in Symbols. Its callers appear on the left in mint. Functions it calls appear on the right in lilac. Arrows always point toward the callee. Hover over a neighbor or focus its button to trace that connection. Activate the button to open its source. The same arrows remain visible with reduced motion enabled.

The preview requests one hop with a limit of 48 nodes. Each side displays six names at a time. Use the arrows beneath a longer list to page through it. Counts reflect the indexed call edges returned for this preview. Missing edges can indicate incomplete indexing or unresolved calls.

The preview checks the root name, file and line before drawing any connections. If the index resolves another definition, inspect the original source or open Survey for further exploration.
