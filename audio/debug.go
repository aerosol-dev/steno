package audio

// Debugf receives optional capture diagnostics. The resident bar wires it
// to live.log so platform capture format issues can be inspected without a
// console window on GUI builds.
var Debugf func(format string, args ...any)
