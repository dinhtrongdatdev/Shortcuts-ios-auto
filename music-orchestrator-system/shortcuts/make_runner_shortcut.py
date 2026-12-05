#!/usr/bin/env python3
"""Builds MusicBridgeRunner.shortcut (unsigned) for the MusicBridge app.

The shortcut polls the app's local server at 127.0.0.1:8080/next, which
answers one line of text: an album link, play_pause, next, exit or wait.

    python3 make_runner_shortcut.py [output] [--port 8080]
    shortcuts sign --mode anyone -i MusicBridgeRunner-unsigned.shortcut -o MusicBridgeRunner.shortcut

Only a signed file can be imported on iPhone (AirDrop it, then tap Add).
"""
import argparse
import plistlib
import uuid

OBJ = "￼"  # placeholder Shortcuts uses for a variable inside text


def new_id():
    return str(uuid.uuid4()).upper()


def output_ref(action_uuid, name):
    return {"OutputUUID": action_uuid, "Type": "ActionOutput", "OutputName": name}


def variable(action_uuid, name):
    """A whole-field variable (e.g. the input of If / Open URLs)."""
    return {"Value": output_ref(action_uuid, name), "WFSerializationType": "WFTextTokenAttachment"}


def text_with(prefix, action_uuid, name):
    """Text made of `prefix` followed by one variable."""
    return {
        "Value": {
            "string": prefix + OBJ,
            "attachmentsByRange": {"{%d, 1}" % len(prefix): output_ref(action_uuid, name)},
        },
        "WFSerializationType": "WFTextTokenString",
    }


def action(identifier, **params):
    return {"WFWorkflowActionIdentifier": identifier, "WFWorkflowActionParameters": params}


IS, CONTAINS = 4, 99  # WFCondition codes


def if_block(input_var, condition, value, body):
    group = new_id()
    start = action("is.workflow.actions.conditional",
                   GroupingIdentifier=group, WFControlFlowMode=0,
                   WFInput={"Type": "Variable", "Variable": input_var},
                   WFCondition=condition, WFConditionalActionString=value)
    otherwise = action("is.workflow.actions.conditional", GroupingIdentifier=group, WFControlFlowMode=1)
    end = action("is.workflow.actions.conditional", GroupingIdentifier=group, WFControlFlowMode=2, UUID=new_id())
    return [start, *body, otherwise, end]


def build(port):
    rand, fetch, text = new_id(), new_id(), new_id()
    repeat_group = new_id()
    line = variable(text, "Text")

    actions = [
        action("is.workflow.actions.number.random", UUID=rand,
               WFRandomNumberMinimum=100000, WFRandomNumberMaximum=999999),
        action("is.workflow.actions.repeat.count", GroupingIdentifier=repeat_group,
               WFControlFlowMode=0, WFRepeatCount=100000),
        action("is.workflow.actions.downloadurl", UUID=fetch,
               WFURL=text_with("http://127.0.0.1:%d/next?rid=" % port, rand, "Random Number"),
               WFHTTPMethod="GET"),
        # Plain text of the answer, so If compares text and Open URLs gets
        # the album link rather than the downloaded file.
        action("is.workflow.actions.gettext", UUID=text,
               WFTextActionText=text_with("", fetch, "Contents of URL")),
        # Any link: https:// album pages and app links such as amznmp3://
        # (Amazon Music plays an album only from its own link).
        *if_block(line, CONTAINS, "://",
                  [action("is.workflow.actions.openurl", WFInput=line, Show=False)]),
        *if_block(line, IS, "play_pause",
                  [action("is.workflow.actions.pausemusic", WFPlayPauseBehavior="Play/Pause")]),
        *if_block(line, IS, "next",
                  [action("is.workflow.actions.skipforward")]),
        *if_block(line, IS, "exit",
                  [action("is.workflow.actions.exit")]),
        action("is.workflow.actions.repeat.count", GroupingIdentifier=repeat_group,
               WFControlFlowMode=2, UUID=new_id()),
    ]
    return {
        "WFWorkflowActions": actions,
        "WFWorkflowClientVersion": "1146.14",
        "WFWorkflowMinimumClientVersion": 900,
        "WFWorkflowMinimumClientVersionString": "900",
        "WFWorkflowIcon": {"WFWorkflowIconStartColor": 463140863, "WFWorkflowIconGlyphNumber": 59511},
        "WFWorkflowImportQuestions": [],
        "WFWorkflowInputContentItemClasses": [],
        "WFWorkflowOutputContentItemClasses": [],
        "WFWorkflowTypes": [],
        "WFQuickActionSurfaces": [],
        "WFWorkflowHasShortcutInputVariables": False,
    }


if __name__ == "__main__":
    ap = argparse.ArgumentParser()
    ap.add_argument("output", nargs="?", default="MusicBridgeRunner-unsigned.shortcut")
    ap.add_argument("--port", type=int, default=8080)
    args = ap.parse_args()
    with open(args.output, "wb") as f:
        plistlib.dump(build(args.port), f, fmt=plistlib.FMT_BINARY)
    print("wrote", args.output)
