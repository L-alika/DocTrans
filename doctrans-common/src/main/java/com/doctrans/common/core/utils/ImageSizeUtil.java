package com.doctrans.common.core.utils;

import javax.imageio.ImageIO;
import javax.imageio.ImageReader;
import javax.imageio.stream.ImageInputStream;
import java.io.File;
import java.io.IOException;
import java.util.Iterator;

/**
 * 图片尺寸读取工具：用 ImageReader 只读文件头获取宽高，
 * 避免 ImageIO.read 全量解码像素（300 DPI 页图每页数十 MB 内存瞬时占用）。
 * 多帧图片（TIFF）取第一帧尺寸，与 ImageIO.read 行为一致。
 */
public final class ImageSizeUtil {

    private ImageSizeUtil() {
    }

    /**
     * 读取图片宽高。
     *
     * @param file 图片文件
     * @return int[]{width, height}；格式不支持或文件损坏时返回 null
     * @throws IOException 读取文件头失败
     */
    public static int[] readSize(File file) throws IOException {
        try (ImageInputStream in = ImageIO.createImageInputStream(file)) {
            if (in == null) {
                return null;
            }
            Iterator<ImageReader> readers = ImageIO.getImageReaders(in);
            if (!readers.hasNext()) {
                return null;
            }
            ImageReader reader = readers.next();
            try {
                reader.setInput(in);
                return new int[]{reader.getWidth(0), reader.getHeight(0)};
            } finally {
                reader.dispose();
            }
        }
    }
}
