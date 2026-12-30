"""The compile cache records this tree's paths as /^dd and /^wt
(Config/Debug.xcconfig). Point LLDB back at the tree this file is in, so
breakpoints and sources resolve. /^dd (package sources) is read from the default
DerivedData: a build into another folder has the same package versions."""
import os


def __lldb_init_module(debugger, _):
    ios = os.path.dirname(os.path.dirname(os.path.realpath(__file__)))
    debugger.HandleCommand(
        f'settings append target.source-map "/^dd" "{ios}/DerivedData" '
        f'"/^wt" "{os.path.dirname(ios)}"'
    )
