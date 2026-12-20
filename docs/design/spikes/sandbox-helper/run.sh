#!/bin/zsh
# Build and run the sandbox spike. Mac mini only, throwaway HOME. Usage: run.sh <path-to-built-abacus> <outdir>
set -eu
here=${0:A:h}; abacus=$1; out=$2
mkdir -p $out; app=$out/SandboxProbe.app
rm -rf $app; mkdir -p $app/Contents/MacOS $app/Contents/Helpers
cp $here/Info.plist $app/Contents/Info.plist
nice -n 10 swiftc -O -o $app/Contents/MacOS/SandboxProbe $here/SandboxProbe.swift
cp $abacus $app/Contents/Helpers/abacus
cp /usr/bin/true $app/Contents/Helpers/tool2
[ -n "${BD:-}" ] && cp $BD $app/Contents/Helpers/bd && codesign --force -s - --options runtime --entitlements $here/helper.entitlements $app/Contents/Helpers/bd
# inside-out, ad-hoc: helper first (sandbox + inherit), then the app (sandbox + user-selected read + app-scope bookmarks)
codesign --force -s - --options runtime --entitlements $here/helper.entitlements $app/Contents/Helpers/abacus
codesign --force -s - --options runtime --entitlements $here/helper.entitlements $app/Contents/Helpers/tool2
codesign --force -s - --options runtime --entitlements ${ENT:-$here/app.entitlements} $app
codesign --verify --strict --verbose=2 $app 2>&1 | tail -2
codesign -d --entitlements - $app/Contents/Helpers/abacus 2>&1 | grep -c inherit || true
