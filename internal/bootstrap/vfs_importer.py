"""
VFS Importer - Custom Python import hook for the virtual file system.

This module provides a MetaPathFinder that allows Python to import modules
directly from the embedded virtual file system without extracting to disk.
"""

import sys
import os
import importlib.abc
import importlib.machinery
import importlib.util
from types import ModuleType
from typing import Optional, Sequence, Union

# This will be populated by the Go runtime with the VFS contents
_VFS_CONTENTS: dict[str, bytes] = {}
_VFS_PACKAGES: set[str] = set()


def register_vfs_content(path: str, content: bytes) -> None:
    """Register a file in the virtual file system."""
    global _VFS_CONTENTS, _VFS_PACKAGES
    _VFS_CONTENTS[path] = content

    # Track packages (directories with __init__.py)
    parts = path.split('/')
    for i in range(len(parts) - 1):
        pkg_path = '/'.join(parts[:i+1])
        if f"{pkg_path}/__init__.py" in _VFS_CONTENTS or path == f"{pkg_path}/__init__.py":
            _VFS_PACKAGES.add(pkg_path.replace('/', '.'))


def get_vfs_content(path: str) -> Optional[bytes]:
    """Get content from the virtual file system."""
    return _VFS_CONTENTS.get(path)


def list_vfs_files() -> list[str]:
    """List all files in the virtual file system."""
    return list(_VFS_CONTENTS.keys())


class VFSFinder(importlib.abc.MetaPathFinder):
    """
    A MetaPathFinder that locates modules in the virtual file system.
    """

    def __init__(self, vfs_prefix: str = ""):
        self.vfs_prefix = vfs_prefix

    def find_spec(
        self,
        fullname: str,
        path: Optional[Sequence[str]] = None,
        target: Optional[ModuleType] = None
    ) -> Optional[importlib.machinery.ModuleSpec]:
        """Find a module spec for the given module name."""

        # Convert module name to path
        parts = fullname.split('.')

        # Check for package (__init__.py)
        pkg_path = '/'.join(parts) + '/__init__.py'
        if self.vfs_prefix:
            pkg_path = f"{self.vfs_prefix}/{pkg_path}"

        if pkg_path in _VFS_CONTENTS:
            return importlib.machinery.ModuleSpec(
                fullname,
                VFSLoader(pkg_path),
                is_package=True,
                origin=f"vfs://{pkg_path}"
            )

        # Check for regular module
        mod_path = '/'.join(parts) + '.py'
        if self.vfs_prefix:
            mod_path = f"{self.vfs_prefix}/{mod_path}"

        if mod_path in _VFS_CONTENTS:
            return importlib.machinery.ModuleSpec(
                fullname,
                VFSLoader(mod_path),
                is_package=False,
                origin=f"vfs://{mod_path}"
            )

        return None


class VFSLoader(importlib.abc.SourceLoader):
    """
    A SourceLoader that loads module source from the virtual file system.
    """

    def __init__(self, vfs_path: str):
        self.vfs_path = vfs_path

    def get_filename(self, fullname: str) -> str:
        """Return the origin (filename) for the module."""
        return f"vfs://{self.vfs_path}"

    def get_data(self, path: str) -> bytes:
        """Return the data (source code) for the module."""
        # Handle both vfs:// URLs and direct paths
        if path.startswith("vfs://"):
            path = path[6:]

        content = _VFS_CONTENTS.get(path)
        if content is None:
            raise FileNotFoundError(f"No such file in VFS: {path}")
        return content


class VFSResourceReader(importlib.abc.ResourceReader):
    """
    A ResourceReader for accessing package resources from the VFS.
    """

    def __init__(self, package_path: str):
        self.package_path = package_path

    def open_resource(self, resource: str):
        """Open a resource for reading."""
        import io
        path = f"{self.package_path}/{resource}"
        content = _VFS_CONTENTS.get(path)
        if content is None:
            raise FileNotFoundError(f"No such resource in VFS: {path}")
        return io.BytesIO(content)

    def resource_path(self, resource: str) -> str:
        """Return the path to a resource (not supported for VFS)."""
        raise FileNotFoundError("VFS resources have no filesystem path")

    def is_resource(self, name: str) -> bool:
        """Check if a name is a resource."""
        path = f"{self.package_path}/{name}"
        return path in _VFS_CONTENTS

    def contents(self):
        """Return an iterator over the contents of the package."""
        prefix = f"{self.package_path}/"
        seen = set()
        for path in _VFS_CONTENTS:
            if path.startswith(prefix):
                remainder = path[len(prefix):]
                if '/' not in remainder:
                    seen.add(remainder)
        return iter(seen)


def install_vfs_importer(vfs_prefix: str = "") -> VFSFinder:
    """
    Install the VFS importer into sys.meta_path.

    Args:
        vfs_prefix: Optional prefix for all VFS paths

    Returns:
        The installed VFSFinder instance
    """
    finder = VFSFinder(vfs_prefix)

    # Insert at the beginning to take priority over default finders
    sys.meta_path.insert(0, finder)

    return finder


def uninstall_vfs_importer(finder: VFSFinder) -> None:
    """Remove the VFS importer from sys.meta_path."""
    try:
        sys.meta_path.remove(finder)
    except ValueError:
        pass


# Auto-install when this module is imported as a bootstrap
if __name__ != "__main__":
    _vfs_finder = install_vfs_importer()
