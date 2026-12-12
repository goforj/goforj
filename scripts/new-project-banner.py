# /// script
# requires-python = ">=3.13"
# dependencies = ["numpy==2.5.5", "pillow==13.0.0", "shapely==2.2.0", "trimesh==5.2.4", "embreex==4.4.0"]
# ///
"""Rebuild the embedded artwork with uv run scripts/new-project-banner.py.

The CLI only needs the compressed terminal cells. The mesh and shading
calculations run here when the source mark or motion changes.
"""

import re
import zlib
from math import pi, sin, sqrt
from pathlib import Path
from xml.etree import ElementTree

import numpy as np
import shapely as sh
import trimesh as tm
from PIL import Image
from trimesh.ray.ray_pyembree import RayMeshIntersector

ROOT = Path(__file__).resolve().parents[1]
SVG = ROOT / "templates/frontend/placeholder/goforj-mark-dark.svg"
OUTPUT = ROOT / "internal/forj/new_project_banner.bin"


def mark_polygon():
    """Read the outer ring and cutout of the straight-sided GoForj mark."""
    path = ElementTree.parse(SVG).find("{http://www.w3.org/2000/svg}path").attrib["d"]
    rings = []
    for ring in path.split("M")[1:]:
        tokens = iter(re.findall(r"[A-Za-z]|-?[\d.]+", ring))
        points = []
        for token in tokens:
            if token == "L":
                continue
            if token == "Z":
                break
            if token == "H":
                x = float(next(tokens))
            elif token == "V":
                y = float(next(tokens))
            else:
                x, y = float(token), float(next(tokens))
            points.append((x - 42.585, y - 50.505))
        rings.append(points)
    return sh.Polygon(rings[0], rings[1:])


def build_mesh():
    """Lift the three regions around the SVG seam onto isometric planes."""
    mark = mark_polygon()
    triangles = []
    left, right, bottom = (-150, -150 / sqrt(3)), (150, -150 / sqrt(3)), (0, 150)
    for edge, a, b in [
        ((left, right), 0, sqrt(2)),
        ((bottom, left), sqrt(1.5), -sqrt(0.5)),
        ((right, bottom), -sqrt(1.5), -sqrt(0.5)),
    ]:
        region = sh.Polygon([(0, 0), *edge])
        normal = np.array([-a, -b, 1]) / sqrt(3)
        u = np.array([1, 0, a]) / np.hypot(1, a)
        basis = np.array([u, np.cross(normal, u)])
        projection = np.array([[1, 0, a], [0, 1, b]]) @ basis.T
        for part in sh.get_parts(mark.intersection(region)):
            face = sh.Polygon(np.asarray(part.exterior.coords) @ projection)
            for triangle in sh.get_parts(sh.constrained_delaunay_triangles(face)):
                triangles.append(
                    np.array(triangle.exterior.coords)[:3] @ basis + [0, 0, 51.6]
                )
    return tm.Trimesh(
        np.vstack(triangles),
        np.arange(3 * len(triangles)).reshape(-1, 3),
        process=False,
    )


def rotate(axis, angle):
    return tm.transformations.rotation_matrix(angle, axis)[:3, :3]


def render(mesh, ray, t):
    """Sample diffuse light, moving reflection and coverage before dithering."""
    width, height = 416, 384
    y, x = np.indices((height, width))
    screen = (
        np.stack(
            [x + 0.5 - width / 2, y + 0.5 - height / 2, np.zeros_like(x)], axis=-1
        ).reshape(-1, 3)
        * 0.285
    )
    q = sin(pi * t) ** 2
    rotation = rotate([1, 0, 0], -0.05 * q) @ rotate([0, -sqrt(2), 1], -0.225 * q)
    start = screen + [0, 0, 135]
    directions = np.tile([0.0, 0.0, -1.0], (len(start), 1))
    hits = ray.intersects_first(start @ rotation, directions @ rotation)
    visible = hits >= 0
    faces = hits[visible]
    normals = mesh.face_normals[faces] @ rotation.T
    normals[normals[:, 2] < 0] *= -1
    points = start[visible].copy()
    delta = mesh.triangles[faces, 0] @ rotation.T - points
    points[:, 2] += (delta * normals).sum(1) / np.maximum(normals[:, 2], 0.00001)
    key = np.array([-0.48, -0.83, 0.72])
    key /= np.linalg.norm(key)
    shade = ray.intersects_any(
        (points + 0.04 * normals) @ rotation, np.tile(key @ rotation, (len(points), 1))
    )
    diffuse = np.clip(normals @ key, 0, 1) * (1 - 0.79 * shade)
    lightness = 0.22 + 0.72 * diffuse - 0.0017 * points[:, 1] + 0.12 * normals[:, 2]
    reflection = 2 * normals * normals[:, 2, None] - [0, 0, 1]
    light = -1.65 + 3.45 * t * t * (3 - 2 * t)
    distance = reflection[:, 0] - light + 0.006 * points[:, 0] + 0.002 * points[:, 1]
    highlight = np.exp(-((distance / 0.25) ** 2)) * 0.77 * np.where(shade, 0.25, 1)
    img = np.zeros_like(start)
    img[visible] = np.stack(
        [
            255 * np.clip((lightness - 0.24) / 0.75, 0, 1),
            255 * highlight,
            np.full(len(points), 255),
        ],
        1,
    )
    return Image.fromarray(img.astype("uint8").reshape(height, width, 3)).resize(
        (312, 288), Image.Resampling.BOX
    )


def cells(values):
    """Group 2 by 4 dots per Braille cell and crop the empty side margins."""
    return values.reshape(12, 4, 26, 2).transpose(0, 2, 1, 3)[:, 2:25].reshape(-1, 8)


def encode(image):
    pixels = np.array(image.resize((52, 48), Image.Resampling.BOX)).astype(float)
    alpha = pixels[:, :, 2]
    lum = np.clip(
        (0.82 * pixels[:, :, 0] + 0.94 * pixels[:, :, 1]) / np.maximum(1, alpha), 0, 1
    )
    bayer = np.array([[0, 8, 2, 10], [12, 4, 14, 6], [3, 11, 1, 9], [15, 7, 13, 5]])
    dots = (alpha >= 120) & (
        (0.81 + 0.24 * lum) > np.tile((bayer + 0.5) / 16, (12, 13))
    )
    code = cells(dots) @ [1, 8, 2, 16, 4, 32, 64, 128]
    level = np.rint(7 * cells(lum * dots).sum(1) / np.maximum(1, cells(dots).sum(1)))
    return np.concatenate((level, code)).astype("uint8")


if __name__ == "__main__":
    mesh = build_mesh()
    ray = RayMeshIntersector(mesh)
    previous = np.zeros(12 * 23 * 2, dtype="uint8")
    raw = bytearray()
    for i in range(88):
        frame = encode(render(mesh, ray, 1 - sqrt(1 - i / 87)))
        raw.extend((frame ^ previous).tobytes())
        previous = frame
    OUTPUT.write_bytes(zlib.compress(raw, 9))
