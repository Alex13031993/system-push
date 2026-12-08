<!-- SPDX-License-Identifier: CC-BY-4.0 -->

# Reproducible Android integration

Platform: crDroid11 / Android15. Do not interpret this as compatibility with arbitrary AOSP. `baselines.json` pins four affected Git projects to their exact public upstream base and current source HEAD; dirty local fuzz/build changes are included in snapshot patches. The patches contain current aggregate source changes, not commit history. Mirror `frameworks/base` includes only push API/service files needed for host SDK/adapter study/testing; integration uses patches, not blanket mirror installation.

The auxiliary `upstream-manifest.xml` is the earlier resolved platform manifest with private remotes/projects removed. It is not a claim of a newly verified complete cold-sync firmware build. For touched projects use the exact `base` revisions from baselines.json; other dependencies retain the auxiliary pins. Public repositories are under crdroidandroid/LineageOS on GitHub and android.googlesource.com as declared in that manifest. Proprietary device blobs and native FaceUnlock/LatinIME libraries are not redistributed and their availability/rights remain a separate blocker for physical firmware reproduction.

In an external disposable platform checkout, verify each project is clean and at its named base; apply in this order:

```sh
git -C "$AOSP_ROOT/frameworks/base" apply --check "$SYSTEM_PUSH_ROOT/aosp/patches/frameworks-base.patch"
git -C "$AOSP_ROOT/frameworks/base" apply "$SYSTEM_PUSH_ROOT/aosp/patches/frameworks-base.patch"
git -C "$AOSP_ROOT/system/sepolicy" apply --check "$SYSTEM_PUSH_ROOT/aosp/patches/system-sepolicy.patch"
git -C "$AOSP_ROOT/system/sepolicy" apply "$SYSTEM_PUSH_ROOT/aosp/patches/system-sepolicy.patch"
git -C "$AOSP_ROOT/packages/apps/FaceUnlock" apply "$SYSTEM_PUSH_ROOT/aosp/patches/packages-apps-FaceUnlock.patch"
git -C "$AOSP_ROOT/packages/inputmethods/LatinIME" apply "$SYSTEM_PUSH_ROOT/aosp/patches/packages-inputmethods-LatinIME.patch"
```

Set AOSP_ROOT and SYSTEM_PUSH_ROOT to your own directories. Check the latter two patches with `git apply --check` first as well. The FaceUnlock/LatinIME changes scope unavailable ARM-only libraries by architecture; they do not qualify native fuzz execution. No platform build/runtime campaign is authorized by this preparation.

The private preparation check applied all four patches to throwaway copies of touched base files. Final public patch includes one fixed-length substitution of a real test installation ID by a synthetic value. Source-derived SDK service integration, framework manifest/API registration, SystemServer, fuzz build rules and sepolicy are included in the frameworks/sepolicy patch. Build appropriate targets using the external platform's envsetup/lunch and `m` instructions. A clean full firmware build, upstream availability and physical source-to-runtime provenance remain NOT VERIFIED for this candidate; do not flash devices based on these static checks.
