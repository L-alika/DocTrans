package com.doctrans.common.utils;

/** Desktop uses its installation data root. Existing standalone servers keep their data. */
public final class DocTransPaths {
    private DocTransPaths() {}

    public static String root() {
        return System.getProperty("doctrans.data.root", System.getProperty("user.home") + "/.pdfutil");
    }
}
