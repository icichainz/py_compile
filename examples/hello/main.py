#!/usr/bin/env python3
"""A simple hello world application to test PyCompile."""

import sys
import os


def main():
    print("🐍 Hello from PyCompile!")
    print(f"Python version: {sys.version}")
    print(f"Arguments: {sys.argv[1:]}")
    print(f"Working directory: {os.getcwd()}")


if __name__ == "__main__":
    main()
