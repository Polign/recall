package local

import "github.com/Polign/recall/internal/recallhome"

// Home is the directory Recall keeps its own configuration and, when nothing
// names a database, its memory in: $RECALL_HOME, else $XDG_DATA_HOME/recall,
// else ~/.local/share/recall. A setup saved before 0.23.0 in
// ~/.config/polign/recall is still found. See recallhome.Home.
func Home() string { return recallhome.Home() }

// LegacyHome is where setups before 0.23.0 lived, ~/.config/polign/recall.
func LegacyHome() string { return recallhome.LegacyHome() }
