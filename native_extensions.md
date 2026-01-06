Most Pragmatic Approaches to Fix Native Extension Compatibility
Here are the approaches ranked from most to least pragmatic:
1. Use Embedded Python's pip at Compile Time (Recommended)
During CompileStandalone, instead of copying from system site-packages:
Extract the embedded Python to a temp location
Use its pip to install dependencies: embedded_python -m pip install <deps> --target=<vfs_dir>
This guarantees ABI compatibility since the same Python that will run the code also installs the packages
Pros: Clean, automatic, works for all packages Cons: Slower builds (downloads packages each time), needs caching strategy
2. Require Matching Python Version
Document that users must have Python 3.13.x installed to use PyCompile with native extensions. Add a version check in the compile command. Pros: Zero code changes, works immediately Cons: Shifts burden to users, limits adoption
3. Download Pre-built Wheels with Version Tags
Use pip's --platform, --python-version, and --only-binary flags to download wheels for the exact target:

pip download pydantic --platform macosx_14_0_arm64 --python-version 313 --only-binary=:all:
Pros: Works without extracting embedded Python Cons: Requires knowing exact platform tags, may fail for packages without pre-built wheels
4. Pure-Python Fallback Mode
For packages with native extensions, try to use pure-Python alternatives or fallback implementations when available. Pros: Maximizes compatibility Cons: Not all packages have pure-Python alternatives, may impact performance
My recommendation: Option 1 is the cleanest long-term solution. The embedded Python from go-embed-python can be extracted temporarily, used to pip install dependencies with correct ABI, then bundled into the VFS. This requires minimal user intervention and "just works."