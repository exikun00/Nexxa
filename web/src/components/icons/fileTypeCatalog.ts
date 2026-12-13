export type FileTypeCategory =
  | 'text'
  | 'page_layout'
  | 'spreadsheet'
  | 'presentation'
  | 'ebook'
  | 'raster_image'
  | 'vector_image'
  | 'camera_raw'
  | 'cad_3d'
  | 'audio'
  | 'video'
  | 'archive'
  | 'code'
  | 'database'
  | 'font'
  | 'executable'
  | 'disk_image'
  | 'backup'
  | 'system'
  | 'security'
  | 'misc'
  | 'unknown';

export type FileGlyphId =
  | 'text'
  | 'markdown'
  | 'word'
  | 'mail'
  | 'pdf'
  | 'layout'
  | 'spreadsheet'
  | 'csv'
  | 'presentation'
  | 'ebook'
  | 'comic'
  | 'image'
  | 'gif'
  | 'design'
  | 'vector'
  | 'camera_raw'
  | 'model_3d'
  | 'cad'
  | 'audio'
  | 'audio_lossless'
  | 'midi'
  | 'playlist'
  | 'video'
  | 'video_project'
  | 'subtitle'
  | 'archive'
  | 'package'
  | 'web_html'
  | 'web_style'
  | 'code_js'
  | 'code_json'
  | 'code_config'
  | 'code_xml'
  | 'code_generic'
  | 'code_python'
  | 'code_go'
  | 'code_rust'
  | 'terminal'
  | 'container'
  | 'diff'
  | 'schema'
  | 'database'
  | 'calendar'
  | 'contact'
  | 'map_geo'
  | 'font'
  | 'executable'
  | 'library'
  | 'disk_image'
  | 'backup'
  | 'certificate'
  | 'key_crypto'
  | 'system'
  | 'torrent'
  | 'game'
  | 'unknown';

export type NativePreviewKind =
  | 'image'
  | 'svg'
  | 'video'
  | 'audio'
  | 'pdf'
  | 'text'
  | 'font'
  | 'zip'
  | null;

export interface FileTypeEntry {
  ext: string;
  category: FileTypeCategory;
  glyphId: FileGlyphId;
  labelEs: string;
  labelEn: string;
  nativePreviewKind: NativePreviewKind;
}

type CompactSpec = [
  ext: string,
  category: FileTypeCategory,
  glyphId: FileGlyphId,
  labelEs: string,
  nativePreviewKind?: NativePreviewKind,
];

const RAW_CATALOG: CompactSpec[] = [
  // Text & Documents
  ['txt', 'text', 'text', 'Documento de texto', 'text'],
  ['text', 'text', 'text', 'Documento de texto', 'text'],
  ['md', 'text', 'markdown', 'Documento Markdown', 'text'],
  ['markdown', 'text', 'markdown', 'Documento Markdown', 'text'],
  ['mdx', 'text', 'markdown', 'Documento MDX', 'text'],
  ['rst', 'text', 'text', 'Documento reStructuredText', 'text'],
  ['adoc', 'text', 'text', 'Documento AsciiDoc', 'text'],
  ['asciidoc', 'text', 'text', 'Documento AsciiDoc', 'text'],
  ['org', 'text', 'text', 'Documento Org-mode', 'text'],
  ['rtf', 'text', 'word', 'Documento de texto enriquecido', null],
  ['doc', 'text', 'word', 'Documento de Word', null],
  ['docx', 'text', 'word', 'Documento de Word', null],
  ['docm', 'text', 'word', 'Documento de Word con macros', null],
  ['dot', 'text', 'word', 'Plantilla de Word', null],
  ['dotx', 'text', 'word', 'Plantilla de Word', null],
  ['odt', 'text', 'word', 'Documento OpenDocument', null],
  ['ott', 'text', 'word', 'Plantilla OpenDocument', null],
  ['pages', 'text', 'word', 'Documento de Pages', null],
  ['wps', 'text', 'word', 'Documento de Works', null],
  ['wpd', 'text', 'word', 'Documento WordPerfect', null],
  ['wri', 'text', 'word', 'Documento Write', null],
  ['abw', 'text', 'word', 'Documento AbiWord', null],
  ['sxw', 'text', 'word', 'Documento StarOffice', null],
  ['gdoc', 'text', 'word', 'Acceso a documento', null],
  ['tex', 'text', 'text', 'Documento LaTeX', 'text'],
  ['latex', 'text', 'text', 'Documento LaTeX', 'text'],
  ['ltx', 'text', 'text', 'Documento LaTeX', 'text'],
  ['bib', 'text', 'text', 'Bibliografía BibTeX', 'text'],
  ['log', 'text', 'text', 'Registro de eventos', 'text'],
  ['nfo', 'text', 'text', 'Archivo de información', 'text'],
  ['me', 'text', 'text', 'Archivo de notas', 'text'],
  ['msg', 'text', 'mail', 'Mensaje de correo', null],
  ['eml', 'text', 'mail', 'Correo electrónico', 'text'],
  ['emlx', 'text', 'mail', 'Correo electrónico de Apple Mail', 'text'],
  ['mbox', 'text', 'mail', 'Buzón de correo', null],
  ['oft', 'text', 'mail', 'Plantilla de correo', null],
  ['fountain', 'text', 'text', 'Guion Fountain', 'text'],
  ['fdx', 'text', 'text', 'Guion Final Draft', null],
  ['opml', 'text', 'code_xml', 'Esquema OPML', 'text'],
  ['man', 'text', 'text', 'Página de manual', 'text'],
  ['note', 'text', 'text', 'Archivo de nota', 'text'],

  // Page Layout & PDF
  ['pdf', 'page_layout', 'pdf', 'Documento PDF', 'pdf'],
  ['indd', 'page_layout', 'layout', 'Diseño de InDesign', null],
  ['indt', 'page_layout', 'layout', 'Plantilla de InDesign', null],
  ['idml', 'page_layout', 'layout', 'Paquete de InDesign', null],
  ['pub', 'page_layout', 'layout', 'Documento de Publisher / Clave pública', null],
  ['oxps', 'page_layout', 'layout', 'Documento OpenXPS', null],
  ['xps', 'page_layout', 'layout', 'Documento XPS', null],
  ['qxd', 'page_layout', 'layout', 'Documento QuarkXPress', null],
  ['qxp', 'page_layout', 'layout', 'Proyecto QuarkXPress', null],
  ['ps', 'page_layout', 'layout', 'Documento PostScript', null],
  ['prn', 'page_layout', 'layout', 'Archivo de impresión', null],
  ['afpub', 'page_layout', 'layout', 'Documento Affinity Publisher', null],
  ['sla', 'page_layout', 'layout', 'Documento Scribus', null],
  ['pmd', 'page_layout', 'layout', 'Documento PageMaker', null],
  ['dvi', 'page_layout', 'layout', 'Documento DVI', null],
  ['mdi', 'page_layout', 'layout', 'Imagen de documento Microsoft', null],

  // Spreadsheets
  ['xls', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Excel', null],
  ['xlsx', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Excel', null],
  ['xlsm', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Excel con macros', null],
  ['xlsb', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo binaria Excel', null],
  ['xlt', 'spreadsheet', 'spreadsheet', 'Plantilla de Excel', null],
  ['xltx', 'spreadsheet', 'spreadsheet', 'Plantilla de Excel', null],
  ['ods', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo OpenDocument', null],
  ['ots', 'spreadsheet', 'spreadsheet', 'Plantilla de hoja de cálculo', null],
  ['fods', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo plana OpenDocument', null],
  ['numbers', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Numbers', null],
  ['csv', 'spreadsheet', 'csv', 'Valores separados por comas (CSV)', 'text'],
  ['tsv', 'spreadsheet', 'csv', 'Valores separados por tabulaciones (TSV)', 'text'],
  ['psv', 'spreadsheet', 'csv', 'Tabla delimitada por barras', 'text'],
  ['wks', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Works', null],
  ['wk1', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Lotus 1-2-3', null],
  ['wk3', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Lotus 1-2-3', null],
  ['dif', 'spreadsheet', 'csv', 'Intercambio de datos de tabla', 'text'],
  ['slk', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo SYLK', 'text'],
  ['xlr', 'spreadsheet', 'spreadsheet', 'Hoja de cálculo Works', null],
  ['gsheet', 'spreadsheet', 'spreadsheet', 'Acceso a hoja de cálculo', null],

  // Presentations
  ['ppt', 'presentation', 'presentation', 'Presentación PowerPoint', null],
  ['pptx', 'presentation', 'presentation', 'Presentación PowerPoint', null],
  ['pptm', 'presentation', 'presentation', 'Presentación PowerPoint con macros', null],
  ['pps', 'presentation', 'presentation', 'Diapositivas PowerPoint', null],
  ['ppsx', 'presentation', 'presentation', 'Diapositivas PowerPoint', null],
  ['pot', 'presentation', 'presentation', 'Plantilla de presentación', null],
  ['potx', 'presentation', 'presentation', 'Plantilla de presentación', null],
  ['odp', 'presentation', 'presentation', 'Presentación OpenDocument', null],
  ['otp', 'presentation', 'presentation', 'Plantilla OpenDocument', null],
  ['fodp', 'presentation', 'presentation', 'Presentación plana OpenDocument', null],
  ['keynote', 'presentation', 'presentation', 'Presentación Keynote', null],
  ['sxi', 'presentation', 'presentation', 'Presentación StarOffice', null],
  ['gslides', 'presentation', 'presentation', 'Acceso a presentación', null],
  ['pez', 'presentation', 'presentation', 'Presentación Prezi', null],

  // eBooks & Comics
  ['epub', 'ebook', 'ebook', 'Libro electrónico EPUB', null],
  ['mobi', 'ebook', 'ebook', 'Libro electrónico Mobipocket', null],
  ['azw', 'ebook', 'ebook', 'Libro electrónico Kindle', null],
  ['azw3', 'ebook', 'ebook', 'Libro electrónico Kindle KF8', null],
  ['kfx', 'ebook', 'ebook', 'Libro electrónico Kindle KFX', null],
  ['fb2', 'ebook', 'ebook', 'Libro electrónico FictionBook', null],
  ['fbz', 'ebook', 'ebook', 'Libro FictionBook comprimido', null],
  ['cbr', 'ebook', 'comic', 'Cómic comprimido RAR', null],
  ['cbz', 'ebook', 'comic', 'Cómic comprimido ZIP', null],
  ['cb7', 'ebook', 'comic', 'Cómic comprimido 7z', null],
  ['cbt', 'ebook', 'comic', 'Cómic comprimido TAR', null],
  ['djvu', 'ebook', 'ebook', 'Documento escaneado DjVu', null],
  ['djv', 'ebook', 'ebook', 'Documento escaneado DjVu', null],
  ['lit', 'ebook', 'ebook', 'Libro electrónico Microsoft', null],
  ['lrf', 'ebook', 'ebook', 'Libro electrónico Sony', null],
  ['pdb', 'ebook', 'ebook', 'Base de datos / eBook Palm', null],
  ['prc', 'ebook', 'ebook', 'Libro electrónico Palm', null],
  ['ibooks', 'ebook', 'ebook', 'Libro Apple Books', null],
  ['acsm', 'ebook', 'ebook', 'Licencia Adobe Digital Editions', null],
  ['opf', 'ebook', 'ebook', 'Metadatos de publicación EPUB', 'text'],

  // Raster Images
  ['jpg', 'raster_image', 'image', 'Imagen JPEG', 'image'],
  ['jpeg', 'raster_image', 'image', 'Imagen JPEG', 'image'],
  ['jpe', 'raster_image', 'image', 'Imagen JPEG', 'image'],
  ['jfif', 'raster_image', 'image', 'Imagen JFIF', 'image'],
  ['png', 'raster_image', 'image', 'Imagen PNG', 'image'],
  ['apng', 'raster_image', 'gif', 'Imagen PNG animada', 'image'],
  ['gif', 'raster_image', 'gif', 'Imagen animada GIF', 'image'],
  ['webp', 'raster_image', 'image', 'Imagen WebP', 'image'],
  ['avif', 'raster_image', 'image', 'Imagen AVIF', 'image'],
  ['bmp', 'raster_image', 'image', 'Imagen mapa de bits BMP', 'image'],
  ['dib', 'raster_image', 'image', 'Imagen mapa de bits DIB', 'image'],
  ['ico', 'raster_image', 'image', 'Icono de aplicación ICO', 'image'],
  ['cur', 'raster_image', 'image', 'Cursor de imagen', null],
  ['icns', 'raster_image', 'image', 'Icono de macOS', null],
  ['tif', 'raster_image', 'image', 'Imagen TIFF', null],
  ['tiff', 'raster_image', 'image', 'Imagen TIFF', null],
  ['heic', 'raster_image', 'image', 'Imagen HEIC', null],
  ['heif', 'raster_image', 'image', 'Imagen HEIF', null],
  ['hif', 'raster_image', 'image', 'Imagen HEIF', null],
  ['jxl', 'raster_image', 'image', 'Imagen JPEG XL', null],
  ['jp2', 'raster_image', 'image', 'Imagen JPEG 2000', null],
  ['j2k', 'raster_image', 'image', 'Imagen JPEG 2000', null],
  ['tga', 'raster_image', 'image', 'Imagen Targa', null],
  ['dds', 'raster_image', 'image', 'Textura DirectDraw', null],
  ['psd', 'raster_image', 'design', 'Documento Adobe Photoshop', null],
  ['psb', 'raster_image', 'design', 'Documento grande Photoshop', null],
  ['xcf', 'raster_image', 'design', 'Proyecto GIMP', null],
  ['kra', 'raster_image', 'design', 'Documento Krita', null],
  ['ora', 'raster_image', 'design', 'Imagen OpenRaster', null],
  ['afphoto', 'raster_image', 'design', 'Documento Affinity Photo', null],
  ['clip', 'raster_image', 'design', 'Ilustración Clip Studio', null],
  ['mdp', 'raster_image', 'design', 'Ilustración MediBang', null],
  ['sai', 'raster_image', 'design', 'Lienzo PaintTool SAI', null],
  ['sai2', 'raster_image', 'design', 'Lienzo PaintTool SAI 2', null],
  ['pdn', 'raster_image', 'design', 'Imagen Paint.NET', null],
  ['cpt', 'raster_image', 'design', 'Imagen Corel PHOTO-PAINT', null],
  ['ase', 'raster_image', 'design', 'Sprite Aseprite', null],
  ['aseprite', 'raster_image', 'design', 'Sprite Aseprite', null],
  ['exr', 'raster_image', 'image', 'Imagen HDR OpenEXR', null],
  ['hdr', 'raster_image', 'image', 'Imagen de alto rango dinámico', null],
  ['pcx', 'raster_image', 'image', 'Imagen PCX', null],
  ['ppm', 'raster_image', 'image', 'Imagen Portable Pixmap', null],
  ['pgm', 'raster_image', 'image', 'Imagen escala de grises PGM', null],
  ['pbm', 'raster_image', 'image', 'Imagen mapa de bits PBM', null],
  ['pnm', 'raster_image', 'image', 'Imagen Portable Anymap', null],
  ['qoi', 'raster_image', 'image', 'Imagen QOI', null],
  ['xbm', 'raster_image', 'image', 'Mapa de bits XBM', null],
  ['xpm', 'raster_image', 'image', 'Mapa de píxeles XPM', null],
  ['wbmp', 'raster_image', 'image', 'Imagen inalámbrica WBMP', null],

  // Vector Images
  ['svg', 'vector_image', 'vector', 'Gráfico vectorial SVG', 'svg'],
  ['svgz', 'vector_image', 'vector', 'Gráfico vectorial SVG comprimido', null],
  ['ai', 'vector_image', 'vector', 'Ilustración Adobe Illustrator', null],
  ['eps', 'vector_image', 'vector', 'Gráfico vectorial EPS', null],
  ['cdr', 'vector_image', 'vector', 'Dibujo CorelDRAW', null],
  ['cmx', 'vector_image', 'vector', 'Gráfico Corel Exchange', null],
  ['fig', 'vector_image', 'vector', 'Diseño Figma', null],
  ['sketch', 'vector_image', 'vector', 'Diseño Sketch', null],
  ['xd', 'vector_image', 'vector', 'Diseño Adobe XD', null],
  ['afdesign', 'vector_image', 'vector', 'Diseño Affinity Designer', null],
  ['vsd', 'vector_image', 'vector', 'Diagrama Visio', null],
  ['vsdx', 'vector_image', 'vector', 'Diagrama Visio', null],
  ['wmf', 'vector_image', 'vector', 'Metarchivo de Windows WMF', null],
  ['emf', 'vector_image', 'vector', 'Metarchivo mejorado EMF', null],
  ['cgm', 'vector_image', 'vector', 'Gráfico vectorial CGM', null],
  ['odg', 'vector_image', 'vector', 'Dibujo OpenDocument', null],
  ['fodg', 'vector_image', 'vector', 'Dibujo plano OpenDocument', null],
  ['drawio', 'vector_image', 'vector', 'Diagrama draw.io', null],

  // Camera RAW
  ['raw', 'camera_raw', 'camera_raw', 'Imagen fotográfica RAW', null],
  ['cr2', 'camera_raw', 'camera_raw', 'Imagen Canon RAW (CR2)', null],
  ['cr3', 'camera_raw', 'camera_raw', 'Imagen Canon RAW (CR3)', null],
  ['crw', 'camera_raw', 'camera_raw', 'Imagen Canon RAW (CRW)', null],
  ['nef', 'camera_raw', 'camera_raw', 'Imagen Nikon RAW (NEF)', null],
  ['nrw', 'camera_raw', 'camera_raw', 'Imagen Nikon RAW (NRW)', null],
  ['arw', 'camera_raw', 'camera_raw', 'Imagen Sony RAW (ARW)', null],
  ['srf', 'camera_raw', 'camera_raw', 'Imagen Sony RAW (SRF)', null],
  ['sr2', 'camera_raw', 'camera_raw', 'Imagen Sony RAW (SR2)', null],
  ['dng', 'camera_raw', 'camera_raw', 'Negativo digital DNG', null],
  ['orf', 'camera_raw', 'camera_raw', 'Imagen Olympus RAW (ORF)', null],
  ['rw2', 'camera_raw', 'camera_raw', 'Imagen Panasonic RAW (RW2)', null],
  ['raf', 'camera_raw', 'camera_raw', 'Imagen Fujifilm RAW (RAF)', null],
  ['pef', 'camera_raw', 'camera_raw', 'Imagen Pentax RAW (PEF)', null],
  ['ptx', 'camera_raw', 'camera_raw', 'Imagen Pentax RAW (PTX)', null],
  ['srw', 'camera_raw', 'camera_raw', 'Imagen Samsung RAW (SRW)', null],
  ['x3f', 'camera_raw', 'camera_raw', 'Imagen Sigma RAW (X3F)', null],
  ['3fr', 'camera_raw', 'camera_raw', 'Imagen Hasselblad RAW', null],
  ['fff', 'camera_raw', 'camera_raw', 'Imagen Hasselblad RAW', null],
  ['iiq', 'camera_raw', 'camera_raw', 'Imagen Phase One RAW', null],
  ['rwl', 'camera_raw', 'camera_raw', 'Imagen Leica RAW', null],
  ['erf', 'camera_raw', 'camera_raw', 'Imagen Epson RAW', null],
  ['kdc', 'camera_raw', 'camera_raw', 'Imagen Kodak RAW', null],
  ['dcr', 'camera_raw', 'camera_raw', 'Imagen Kodak RAW', null],
  ['mos', 'camera_raw', 'camera_raw', 'Imagen Leaf RAW', null],
  ['mef', 'camera_raw', 'camera_raw', 'Imagen Mamiya RAW', null],
  ['mrw', 'camera_raw', 'camera_raw', 'Imagen Minolta RAW', null],

  // 3D Models & CAD
  ['obj', 'cad_3d', 'model_3d', 'Modelo 3D Wavefront OBJ', null],
  ['mtl', 'cad_3d', 'model_3d', 'Biblioteca de materiales 3D', 'text'],
  ['fbx', 'cad_3d', 'model_3d', 'Escena 3D Autodesk FBX', null],
  ['stl', 'cad_3d', 'model_3d', 'Malla 3D STL', null],
  ['gltf', 'cad_3d', 'model_3d', 'Modelo 3D glTF', null],
  ['glb', 'cad_3d', 'model_3d', 'Modelo 3D binario GLB', null],
  ['blend', 'cad_3d', 'model_3d', 'Proyecto 3D Blender', null],
  ['3ds', 'cad_3d', 'model_3d', 'Escena 3D Studio', null],
  ['max', 'cad_3d', 'model_3d', 'Escena Autodesk 3ds Max', null],
  ['dae', 'cad_3d', 'model_3d', 'Modelo 3D COLLADA', null],
  ['usd', 'cad_3d', 'model_3d', 'Escena 3D Universal USD', null],
  ['usda', 'cad_3d', 'model_3d', 'Escena 3D USD ASCII', 'text'],
  ['usdc', 'cad_3d', 'model_3d', 'Escena 3D USD binaria', null],
  ['usdz', 'cad_3d', 'model_3d', 'Paquete 3D AR USDZ', null],
  ['ply', 'cad_3d', 'model_3d', 'Nube de puntos / Malla PLY', null],
  ['off', 'cad_3d', 'model_3d', 'Geometría 3D OFF', null],
  ['3mf', 'cad_3d', 'model_3d', 'Modelo de impresión 3D 3MF', null],
  ['amf', 'cad_3d', 'model_3d', 'Modelo aditivo AMF', null],
  ['c4d', 'cad_3d', 'model_3d', 'Escena Cinema 4D', null],
  ['ma', 'cad_3d', 'model_3d', 'Escena Autodesk Maya', null],
  ['mb', 'cad_3d', 'model_3d', 'Escena binaria Maya', null],
  ['lwo', 'cad_3d', 'model_3d', 'Objeto LightWave 3D', null],
  ['x3d', 'cad_3d', 'model_3d', 'Gráfico 3D X3D', null],
  ['wrl', 'cad_3d', 'model_3d', 'Mundo 3D VRML', null],
  ['abc', 'cad_3d', 'model_3d', 'Caché 3D Alembic', null],
  ['ztl', 'cad_3d', 'model_3d', 'Escultura ZBrush', null],
  ['skp', 'cad_3d', 'cad', 'Modelo SketchUp', null],
  ['dwg', 'cad_3d', 'cad', 'Plano CAD AutoCAD DWG', null],
  ['dxf', 'cad_3d', 'cad', 'Intercambio CAD DXF', null],
  ['dwf', 'cad_3d', 'cad', 'Diseño web CAD DWF', null],
  ['step', 'cad_3d', 'cad', 'Modelo CAD STEP', null],
  ['stp', 'cad_3d', 'cad', 'Modelo CAD STEP', null],
  ['iges', 'cad_3d', 'cad', 'Modelo CAD IGES', null],
  ['igs', 'cad_3d', 'cad', 'Modelo CAD IGES', null],
  ['sat', 'cad_3d', 'cad', 'Modelo sólido ACIS', null],
  ['ifc', 'cad_3d', 'cad', 'Modelo BIM IFC', null],
  ['sldprt', 'cad_3d', 'cad', 'Pieza SolidWorks', null],
  ['sldasm', 'cad_3d', 'cad', 'Ensamblaje SolidWorks', null],
  ['ipt', 'cad_3d', 'cad', 'Pieza Autodesk Inventor', null],
  ['iam', 'cad_3d', 'cad', 'Ensamblaje Autodesk Inventor', null],
  ['3dm', 'cad_3d', 'cad', 'Modelo 3D Rhino', null],
  ['f3d', 'cad_3d', 'cad', 'Diseño Fusion 360', null],
  ['scad', 'cad_3d', 'cad', 'Script CAD OpenSCAD', 'text'],

  // Audio
  ['mp3', 'audio', 'audio', 'Audio MP3', 'audio'],
  ['wav', 'audio', 'audio_lossless', 'Audio WAV', 'audio'],
  ['wave', 'audio', 'audio_lossless', 'Audio WAV', 'audio'],
  ['flac', 'audio', 'audio_lossless', 'Audio sin pérdida FLAC', 'audio'],
  ['aac', 'audio', 'audio', 'Audio AAC', 'audio'],
  ['m4a', 'audio', 'audio', 'Audio MPEG-4 (M4A)', 'audio'],
  ['m4b', 'audio', 'audio', 'Audiolibro M4B', 'audio'],
  ['m4r', 'audio', 'audio', 'Tono de llamada M4R', 'audio'],
  ['ogg', 'audio', 'audio', 'Audio Ogg Vorbis', 'audio'],
  ['oga', 'audio', 'audio', 'Audio Ogg', 'audio'],
  ['opus', 'audio', 'audio', 'Audio Opus', 'audio'],
  ['wma', 'audio', 'audio', 'Audio Windows Media', null],
  ['aiff', 'audio', 'audio_lossless', 'Audio AIFF', null],
  ['aif', 'audio', 'audio_lossless', 'Audio AIFF', null],
  ['aifc', 'audio', 'audio_lossless', 'Audio AIFF comprimido', null],
  ['alac', 'audio', 'audio_lossless', 'Audio Apple Lossless', null],
  ['caf', 'audio', 'audio_lossless', 'Audio Core Audio (CAF)', null],
  ['mid', 'audio', 'midi', 'Secuencia MIDI', null],
  ['midi', 'audio', 'midi', 'Secuencia MIDI', null],
  ['kar', 'audio', 'midi', 'Karaoke MIDI', null],
  ['amr', 'audio', 'audio', 'Audio de voz AMR', null],
  ['awb', 'audio', 'audio', 'Audio AMR banda ancha', null],
  ['ac3', 'audio', 'audio', 'Audio Dolby Digital AC-3', null],
  ['eac3', 'audio', 'audio', 'Audio Dolby Digital Plus', null],
  ['dts', 'audio', 'audio_lossless', 'Audio DTS Surround', null],
  ['ape', 'audio', 'audio_lossless', 'Audio sin pérdida Monkey', null],
  ['wv', 'audio', 'audio_lossless', 'Audio sin pérdida WavPack', null],
  ['mpc', 'audio', 'audio', 'Audio Musepack', null],
  ['mka', 'audio', 'audio', 'Audio Matroska', null],
  ['ra', 'audio', 'audio', 'Audio RealAudio', null],
  ['ram', 'audio', 'playlist', 'Metarchivo RealAudio', null],
  ['au', 'audio', 'audio', 'Audio Sun/NeXT', null],
  ['snd', 'audio', 'audio', 'Archivo de sonido', null],
  ['dsf', 'audio', 'audio_lossless', 'Audio DSD de alta resolución', null],
  ['dff', 'audio', 'audio_lossless', 'Audio DSDIFF', null],
  ['spx', 'audio', 'audio', 'Audio de voz Speex', null],
  ['gsm', 'audio', 'audio', 'Audio GSM', null],
  ['voc', 'audio', 'audio', 'Audio Creative Voice', null],
  ['xm', 'audio', 'midi', 'Módulo tracker XM', null],
  ['it', 'audio', 'midi', 'Módulo Impulse Tracker', null],
  ['s3m', 'audio', 'midi', 'Módulo ScreamTracker', null],
  ['sf2', 'audio', 'midi', 'Banco de sonidos SoundFont', null],
  ['sfz', 'audio', 'midi', 'Instrumento SFZ', 'text'],
  ['m3u', 'audio', 'playlist', 'Lista de reproducción M3U', 'text'],
  ['m3u8', 'audio', 'playlist', 'Lista de reproducción M3U8', 'text'],
  ['pls', 'audio', 'playlist', 'Lista de reproducción PLS', 'text'],
  ['xspf', 'audio', 'playlist', 'Lista de reproducción XSPF', 'text'],
  ['cue', 'audio', 'playlist', 'Hoja de pistas CUE', 'text'],
  ['aup', 'audio', 'audio_lossless', 'Proyecto Audacity', null],
  ['aup3', 'audio', 'audio_lossless', 'Proyecto Audacity 3', null],
  ['flp', 'audio', 'midi', 'Proyecto FL Studio', null],
  ['als', 'audio', 'midi', 'Proyecto Ableton Live', null],

  // Video & Subtitles
  ['mp4', 'video', 'video', 'Video MP4', 'video'],
  ['m4v', 'video', 'video', 'Video M4V', 'video'],
  ['webm', 'video', 'video', 'Video WebM', 'video'],
  ['ogv', 'video', 'video', 'Video Ogg', 'video'],
  ['mov', 'video', 'video', 'Video QuickTime MOV', 'video'],
  ['qt', 'video', 'video', 'Video QuickTime', null],
  ['mkv', 'video', 'video', 'Video Matroska MKV', null],
  ['avi', 'video', 'video', 'Video AVI', null],
  ['wmv', 'video', 'video', 'Video Windows Media', null],
  ['asf', 'video', 'video', 'Video ASF', null],
  ['flv', 'video', 'video', 'Video Flash FLV', null],
  ['f4v', 'video', 'video', 'Video Flash F4V', null],
  ['mpeg', 'video', 'video', 'Video MPEG', null],
  ['mpg', 'video', 'video', 'Video MPEG', null],
  ['mpe', 'video', 'video', 'Video MPEG', null],
  ['m2v', 'video', 'video', 'Flujo de video MPEG-2', null],
  ['mp2', 'video', 'video', 'Multimedia MPEG-2', null],
  ['3gp', 'video', 'video', 'Video móvil 3GP', null],
  ['3g2', 'video', 'video', 'Video móvil 3G2', null],
  ['mts', 'video', 'video', 'Video AVCHD (MTS)', null],
  ['m2ts', 'video', 'video', 'Video Blu-ray (M2TS)', null],
  ['vob', 'video', 'video', 'Video DVD (VOB)', null],
  ['ifo', 'video', 'video', 'Información DVD (IFO)', null],
  ['rm', 'video', 'video', 'Video RealMedia', null],
  ['rmvb', 'video', 'video', 'Video RealMedia variable', null],
  ['divx', 'video', 'video', 'Video DivX', null],
  ['swf', 'video', 'video', 'Animación Shockwave Flash', null],
  ['mxf', 'video', 'video', 'Video profesional MXF', null],
  ['h264', 'video', 'video', 'Flujo de video H.264', null],
  ['h265', 'video', 'video', 'Flujo de video H.265', null],
  ['hevc', 'video', 'video', 'Flujo de video HEVC', null],
  ['srt', 'video', 'subtitle', 'Subtítulos SubRip (SRT)', 'text'],
  ['vtt', 'video', 'subtitle', 'Subtítulos WebVTT', 'text'],
  ['ass', 'video', 'subtitle', 'Subtítulos Advanced SubStation', 'text'],
  ['ssa', 'video', 'subtitle', 'Subtítulos SubStation Alpha', 'text'],
  ['sub', 'video', 'subtitle', 'Subtítulos SUB', null],
  ['sbv', 'video', 'subtitle', 'Subtítulos YouTube SBV', 'text'],
  ['smi', 'video', 'subtitle', 'Subtítulos SAMI', 'text'],
  ['prproj', 'video', 'video_project', 'Proyecto Adobe Premiere', null],
  ['aep', 'video', 'video_project', 'Proyecto Adobe After Effects', null],
  ['drp', 'video', 'video_project', 'Proyecto DaVinci Resolve', null],
  ['kdenlive', 'video', 'video_project', 'Proyecto Kdenlive', null],
  ['fcpxml', 'video', 'video_project', 'Proyecto Final Cut Pro', 'text'],
  ['veg', 'video', 'video_project', 'Proyecto Vegas Pro', null],
  ['mlt', 'video', 'video_project', 'Proyecto Shotcut MLT', 'text'],

  // Compressed & Archives
  ['zip', 'archive', 'archive', 'Archivo comprimido ZIP', 'zip'],
  ['zipx', 'archive', 'archive', 'Archivo comprimido ZIPX', null],
  ['rar', 'archive', 'archive', 'Archivo comprimido RAR', null],
  ['7z', 'archive', 'archive', 'Archivo comprimido 7-Zip', null],
  ['tar', 'archive', 'archive', 'Archivo empaquetado TAR', null],
  ['gz', 'archive', 'archive', 'Archivo comprimido GZIP', null],
  ['gzip', 'archive', 'archive', 'Archivo comprimido GZIP', null],
  ['tgz', 'archive', 'archive', 'Archivo TAR comprimido (TGZ)', null],
  ['bz2', 'archive', 'archive', 'Archivo comprimido BZIP2', null],
  ['tbz2', 'archive', 'archive', 'Archivo TAR.BZ2', null],
  ['xz', 'archive', 'archive', 'Archivo comprimido XZ', null],
  ['txz', 'archive', 'archive', 'Archivo TAR.XZ', null],
  ['zst', 'archive', 'archive', 'Archivo comprimido Zstandard', null],
  ['zstd', 'archive', 'archive', 'Archivo comprimido Zstandard', null],
  ['lz', 'archive', 'archive', 'Archivo comprimido Lzip', null],
  ['lz4', 'archive', 'archive', 'Archivo comprimido LZ4', null],
  ['lzma', 'archive', 'archive', 'Archivo comprimido LZMA', null],
  ['lzh', 'archive', 'archive', 'Archivo comprimido LZH', null],
  ['lha', 'archive', 'archive', 'Archivo comprimido LHA', null],
  ['cab', 'archive', 'archive', 'Paquete Windows Cabinet', null],
  ['arj', 'archive', 'archive', 'Archivo comprimido ARJ', null],
  ['ace', 'archive', 'archive', 'Archivo comprimido ACE', null],
  ['cpio', 'archive', 'archive', 'Archivo empaquetado CPIO', null],
  ['sit', 'archive', 'archive', 'Archivo comprimido StuffIt', null],
  ['sitx', 'archive', 'archive', 'Archivo comprimido StuffIt X', null],
  ['z', 'archive', 'archive', 'Archivo comprimido Unix', null],
  ['jar', 'archive', 'package', 'Paquete Java (JAR)', null],
  ['war', 'archive', 'package', 'Aplicación web Java (WAR)', null],
  ['ear', 'archive', 'package', 'Aplicación empresarial Java', null],
  ['xpi', 'archive', 'package', 'Extensión de navegador XPI', null],
  ['crx', 'archive', 'package', 'Extensión Chrome CRX', null],
  ['nupkg', 'archive', 'package', 'Paquete NuGet', null],
  ['whl', 'archive', 'package', 'Paquete Python Wheel', null],
  ['egg', 'archive', 'package', 'Paquete Python Egg', null],
  ['gem', 'archive', 'package', 'Paquete RubyGem', null],
  ['vsix', 'archive', 'package', 'Extensión Visual Studio', null],

  // Code, Developer & Web
  ['html', 'code', 'web_html', 'Documento HTML', 'text'],
  ['htm', 'code', 'web_html', 'Documento HTML', 'text'],
  ['xhtml', 'code', 'web_html', 'Documento XHTML', 'text'],
  ['mhtml', 'code', 'web_html', 'Archivo web MHTML', null],
  ['mht', 'code', 'web_html', 'Archivo web MHT', null],
  ['css', 'code', 'web_style', 'Hoja de estilos CSS', 'text'],
  ['scss', 'code', 'web_style', 'Hoja de estilos SCSS', 'text'],
  ['sass', 'code', 'web_style', 'Hoja de estilos Sass', 'text'],
  ['less', 'code', 'web_style', 'Hoja de estilos Less', 'text'],
  ['styl', 'code', 'web_style', 'Hoja de estilos Stylus', 'text'],
  ['pcss', 'code', 'web_style', 'Hoja de estilos PostCSS', 'text'],
  ['js', 'code', 'code_js', 'Código JavaScript', 'text'],
  ['mjs', 'code', 'code_js', 'Módulo JavaScript (ESM)', 'text'],
  ['cjs', 'code', 'code_js', 'Módulo JavaScript (CommonJS)', 'text'],
  ['jsx', 'code', 'code_js', 'Componente React JSX', 'text'],
  ['ts', 'code', 'code_js', 'Código TypeScript', 'text'],
  ['cts', 'code', 'code_js', 'Módulo TypeScript (CJS)', 'text'],
  ['tsx', 'code', 'code_js', 'Componente React TSX', 'text'],
  ['vue', 'code', 'web_html', 'Componente Vue', 'text'],
  ['svelte', 'code', 'web_html', 'Componente Svelte', 'text'],
  ['astro', 'code', 'web_html', 'Componente Astro', 'text'],
  ['json', 'code', 'code_json', 'Datos JSON', 'text'],
  ['jsonc', 'code', 'code_json', 'Datos JSON con comentarios', 'text'],
  ['json5', 'code', 'code_json', 'Datos JSON5', 'text'],
  ['jsonl', 'code', 'code_json', 'Líneas JSON (JSONL)', 'text'],
  ['ndjson', 'code', 'code_json', 'Datos NDJSON', 'text'],
  ['har', 'code', 'code_json', 'Registro HTTP HAR', 'text'],
  ['yaml', 'code', 'code_config', 'Configuración YAML', 'text'],
  ['yml', 'code', 'code_config', 'Configuración YAML', 'text'],
  ['toml', 'code', 'code_config', 'Configuración TOML', 'text'],
  ['xml', 'code', 'code_xml', 'Documento XML', 'text'],
  ['xsl', 'code', 'code_xml', 'Hoja de estilo XSL', 'text'],
  ['xslt', 'code', 'code_xml', 'Transformación XSLT', 'text'],
  ['xsd', 'code', 'code_xml', 'Esquema XML (XSD)', 'text'],
  ['dtd', 'code', 'code_xml', 'Definición de tipo DTD', 'text'],
  ['wsdl', 'code', 'code_xml', 'Definición de servicio WSDL', 'text'],
  ['rss', 'code', 'code_xml', 'Canal RSS', 'text'],
  ['atom', 'code', 'code_xml', 'Canal Atom', 'text'],
  ['py', 'code', 'code_python', 'Código Python', 'text'],
  ['pyw', 'code', 'code_python', 'Script Python sin consola', 'text'],
  ['pyi', 'code', 'code_python', 'Definición de tipos Python', 'text'],
  ['pyx', 'code', 'code_python', 'Código Cython', 'text'],
  ['pyc', 'code', 'code_python', 'Bytecode compilado Python', null],
  ['ipynb', 'code', 'code_python', 'Cuaderno Jupyter', 'text'],
  ['go', 'code', 'code_go', 'Código Go', 'text'],
  ['mod', 'code', 'code_go', 'Módulo Go', 'text'],
  ['sum', 'code', 'code_go', 'Sumas de verificación', 'text'],
  ['rs', 'code', 'code_rust', 'Código Rust', 'text'],
  ['java', 'code', 'code_generic', 'Código Java', 'text'],
  ['class', 'code', 'code_generic', 'Bytecode Java', null],
  ['kt', 'code', 'code_generic', 'Código Kotlin', 'text'],
  ['kts', 'code', 'code_generic', 'Script Kotlin', 'text'],
  ['groovy', 'code', 'code_generic', 'Código Groovy', 'text'],
  ['gradle', 'code', 'code_config', 'Script de compilación Gradle', 'text'],
  ['c', 'code', 'code_generic', 'Código C', 'text'],
  ['h', 'code', 'code_generic', 'Cabecera C/C++', 'text'],
  ['cpp', 'code', 'code_generic', 'Código C++', 'text'],
  ['cc', 'code', 'code_generic', 'Código C++', 'text'],
  ['cxx', 'code', 'code_generic', 'Código C++', 'text'],
  ['hpp', 'code', 'code_generic', 'Cabecera C++', 'text'],
  ['hh', 'code', 'code_generic', 'Cabecera C++', 'text'],
  ['hxx', 'code', 'code_generic', 'Cabecera C++', 'text'],
  ['ino', 'code', 'code_generic', 'Código Arduino', 'text'],
  ['cs', 'code', 'code_generic', 'Código C#', 'text'],
  ['csx', 'code', 'code_generic', 'Script C#', 'text'],
  ['vb', 'code', 'code_generic', 'Código Visual Basic', 'text'],
  ['fs', 'code', 'code_generic', 'Código F#', 'text'],
  ['fsx', 'code', 'code_generic', 'Script F#', 'text'],
  ['php', 'code', 'code_generic', 'Código PHP', 'text'],
  ['phtml', 'code', 'web_html', 'Plantilla PHP HTML', 'text'],
  ['rb', 'code', 'code_generic', 'Código Ruby', 'text'],
  ['erb', 'code', 'web_html', 'Plantilla Ruby ERB', 'text'],
  ['rake', 'code', 'code_generic', 'Tarea Rake', 'text'],
  ['swift', 'code', 'code_generic', 'Código Swift', 'text'],
  ['m', 'code', 'code_generic', 'Código Objective-C / MATLAB', 'text'],
  ['mm', 'code', 'code_generic', 'Código Objective-C++', 'text'],
  ['dart', 'code', 'code_generic', 'Código Dart', 'text'],
  ['lua', 'code', 'code_generic', 'Script Lua', 'text'],
  ['r', 'code', 'code_generic', 'Código R', 'text'],
  ['rmd', 'code', 'markdown', 'Documento R Markdown', 'text'],
  ['scala', 'code', 'code_generic', 'Código Scala', 'text'],
  ['sc', 'code', 'code_generic', 'Script Scala', 'text'],
  ['clj', 'code', 'code_generic', 'Código Clojure', 'text'],
  ['cljs', 'code', 'code_generic', 'Código ClojureScript', 'text'],
  ['edn', 'code', 'code_json', 'Datos EDN', 'text'],
  ['ex', 'code', 'code_generic', 'Código Elixir', 'text'],
  ['exs', 'code', 'code_generic', 'Script Elixir', 'text'],
  ['erl', 'code', 'code_generic', 'Código Erlang', 'text'],
  ['hrl', 'code', 'code_generic', 'Cabecera Erlang', 'text'],
  ['hs', 'code', 'code_generic', 'Código Haskell', 'text'],
  ['ml', 'code', 'code_generic', 'Código OCaml', 'text'],
  ['elm', 'code', 'code_generic', 'Código Elm', 'text'],
  ['zig', 'code', 'code_generic', 'Código Zig', 'text'],
  ['nim', 'code', 'code_generic', 'Código Nim', 'text'],
  ['v', 'code', 'code_generic', 'Código V / Verilog', 'text'],
  ['jl', 'code', 'code_generic', 'Código Julia', 'text'],
  ['pl', 'code', 'code_generic', 'Script Perl', 'text'],
  ['pm', 'code', 'code_generic', 'Módulo Perl', 'text'],
  ['tcl', 'code', 'code_generic', 'Script Tcl', 'text'],
  ['awk', 'code', 'terminal', 'Script AWK', 'text'],
  ['sed', 'code', 'terminal', 'Script sed', 'text'],
  ['f90', 'code', 'code_generic', 'Código Fortran 90', 'text'],
  ['pas', 'code', 'code_generic', 'Código Pascal', 'text'],
  ['asm', 'code', 'code_generic', 'Código ensamblador', 'text'],
  ['s', 'code', 'code_generic', 'Código ensamblador', 'text'],
  ['sol', 'code', 'code_generic', 'Contrato Solidity', 'text'],
  ['wgsl', 'code', 'code_generic', 'Shader WebGPU WGSL', 'text'],
  ['glsl', 'code', 'code_generic', 'Shader OpenGL GLSL', 'text'],
  ['vert', 'code', 'code_generic', 'Shader de vértices', 'text'],
  ['frag', 'code', 'code_generic', 'Shader de fragmentos', 'text'],
  ['hlsl', 'code', 'code_generic', 'Shader DirectX HLSL', 'text'],
  ['sh', 'code', 'terminal', 'Script de shell', 'text'],
  ['bash', 'code', 'terminal', 'Script Bash', 'text'],
  ['zsh', 'code', 'terminal', 'Script Zsh', 'text'],
  ['fish', 'code', 'terminal', 'Script Fish', 'text'],
  ['ksh', 'code', 'terminal', 'Script KornShell', 'text'],
  ['ps1', 'code', 'terminal', 'Script PowerShell', 'text'],
  ['psm1', 'code', 'terminal', 'Módulo PowerShell', 'text'],
  ['psd1', 'code', 'terminal', 'Manifiesto PowerShell', 'text'],
  ['bat', 'code', 'terminal', 'Script por lotes (BAT)', 'text'],
  ['cmd', 'code', 'terminal', 'Script de comandos Windows', 'text'],
  ['vbs', 'code', 'terminal', 'Script VBScript', 'text'],
  ['dockerfile', 'code', 'container', 'Archivo Dockerfile', 'text'],
  ['makefile', 'code', 'terminal', 'Archivo Makefile', 'text'],
  ['mk', 'code', 'terminal', 'Reglas de compilación Make', 'text'],
  ['cmake', 'code', 'code_config', 'Configuración CMake', 'text'],
  ['ninja', 'code', 'code_config', 'Archivo de compilación Ninja', 'text'],
  ['bazel', 'code', 'code_config', 'Archivo Bazel', 'text'],
  ['bzl', 'code', 'code_config', 'Extensión Starlark Bazel', 'text'],
  ['tf', 'code', 'code_config', 'Infraestructura Terraform', 'text'],
  ['tfvars', 'code', 'code_config', 'Variables Terraform', 'text'],
  ['hcl', 'code', 'code_config', 'Configuración HCL', 'text'],
  ['nix', 'code', 'code_config', 'Expresión Nix', 'text'],
  ['graphql', 'code', 'schema', 'Esquema GraphQL', 'text'],
  ['gql', 'code', 'schema', 'Consulta GraphQL', 'text'],
  ['proto', 'code', 'schema', 'Definición Protocol Buffers', 'text'],
  ['thrift', 'code', 'schema', 'Definición Apache Thrift', 'text'],
  ['wasm', 'code', 'library', 'Módulo WebAssembly', null],
  ['wat', 'code', 'code_generic', 'Texto WebAssembly', 'text'],
  ['diff', 'code', 'diff', 'Diferencias de código (Diff)', 'text'],
  ['patch', 'code', 'diff', 'Parche de código (Patch)', 'text'],
  ['map', 'code', 'code_json', 'Mapa de código fuente', 'text'],
  ['lock', 'code', 'code_config', 'Archivo de bloqueo de dependencias', 'text'],
  ['csproj', 'code', 'code_xml', 'Proyecto C# (.csproj)', 'text'],
  ['sln', 'code', 'code_config', 'Solución Visual Studio', 'text'],
  ['jsp', 'code', 'web_html', 'Página JavaServer (JSP)', 'text'],
  ['asp', 'code', 'web_html', 'Página Active Server (ASP)', 'text'],
  ['aspx', 'code', 'web_html', 'Página ASP.NET', 'text'],
  ['ejs', 'code', 'web_html', 'Plantilla EJS', 'text'],
  ['hbs', 'code', 'web_html', 'Plantilla Handlebars', 'text'],
  ['pug', 'code', 'web_html', 'Plantilla Pug', 'text'],
  ['twig', 'code', 'web_html', 'Plantilla Twig', 'text'],
  ['jinja', 'code', 'web_html', 'Plantilla Jinja', 'text'],
  ['j2', 'code', 'web_html', 'Plantilla Jinja2', 'text'],
  ['liquid', 'code', 'web_html', 'Plantilla Liquid', 'text'],

  // Databases & Structured Data
  ['sql', 'database', 'database', 'Script de base de datos SQL', 'text'],
  ['db', 'database', 'database', 'Base de datos', null],
  ['sqlite', 'database', 'database', 'Base de datos SQLite', null],
  ['sqlite3', 'database', 'database', 'Base de datos SQLite 3', null],
  ['db3', 'database', 'database', 'Base de datos SQLite', null],
  ['s3db', 'database', 'database', 'Base de datos SQLite', null],
  ['mdb', 'database', 'database', 'Base de datos Microsoft Access', null],
  ['accdb', 'database', 'database', 'Base de datos Microsoft Access', null],
  ['mdf', 'database', 'database', 'Base de datos SQL Server', null],
  ['ldf', 'database', 'database', 'Registro de transacciones SQL', null],
  ['fdb', 'database', 'database', 'Base de datos Firebird', null],
  ['gdb', 'database', 'database', 'Base de datos InterBase / GIS', null],
  ['fmp12', 'database', 'database', 'Base de datos FileMaker', null],
  ['parquet', 'database', 'database', 'Datos columnares Parquet', null],
  ['avro', 'database', 'schema', 'Datos serializados Avro', null],
  ['orc', 'database', 'database', 'Datos columnares ORC', null],
  ['arrow', 'database', 'database', 'Datos Apache Arrow', null],
  ['feather', 'database', 'database', 'Datos Feather', null],
  ['hdf5', 'database', 'database', 'Datos científicos HDF5', null],
  ['h5', 'database', 'database', 'Datos científicos HDF5', null],
  ['nc', 'database', 'database', 'Datos científicos NetCDF', null],
  ['mat', 'database', 'database', 'Datos MATLAB', null],
  ['rds', 'database', 'database', 'Objeto serializado R', null],
  ['dta', 'database', 'database', 'Conjunto de datos Stata', null],
  ['dbf', 'database', 'database', 'Tabla de base de datos DBF', null],
  ['dat', 'database', 'database', 'Archivo de datos', null],
  ['sav', 'database', 'database', 'Archivo de datos / partida', null],
  ['npy', 'database', 'database', 'Matriz NumPy', null],
  ['npz', 'database', 'database', 'Matrices NumPy comprimidas', null],
  ['pkl', 'database', 'database', 'Objeto Python Pickle', null],
  ['pickle', 'database', 'database', 'Objeto Python Pickle', null],
  ['onnx', 'database', 'schema', 'Modelo de IA ONNX', null],
  ['safetensors', 'database', 'schema', 'Pesos de modelo Safetensors', null],
  ['gguf', 'database', 'schema', 'Modelo cuantizado GGUF', null],
  ['vcf', 'database', 'contact', 'Tarjeta de contacto vCard', 'text'],
  ['vcard', 'database', 'contact', 'Tarjeta de contacto vCard', 'text'],
  ['ics', 'database', 'calendar', 'Evento de calendario iCalendar', 'text'],
  ['ical', 'database', 'calendar', 'Calendario iCal', 'text'],
  ['vcs', 'database', 'calendar', 'Evento vCalendar', 'text'],
  ['gpx', 'database', 'map_geo', 'Ruta GPS (GPX)', 'text'],
  ['kml', 'database', 'map_geo', 'Mapa Keyhole (KML)', 'text'],
  ['kmz', 'database', 'map_geo', 'Mapa KML comprimido', null],
  ['geojson', 'database', 'map_geo', 'Datos geográficos GeoJSON', 'text'],
  ['topojson', 'database', 'map_geo', 'Topología geográfica TopoJSON', 'text'],
  ['shp', 'database', 'map_geo', 'Capa cartográfica Shapefile', null],
  ['osm', 'database', 'map_geo', 'Datos OpenStreetMap', 'text'],
  ['mbtiles', 'database', 'map_geo', 'Teselas de mapa MBTiles', null],

  // Fonts
  ['ttf', 'font', 'font', 'Fuente TrueType (TTF)', 'font'],
  ['otf', 'font', 'font', 'Fuente OpenType (OTF)', 'font'],
  ['woff', 'font', 'font', 'Fuente web WOFF', 'font'],
  ['woff2', 'font', 'font', 'Fuente web WOFF2', 'font'],
  ['eot', 'font', 'font', 'Fuente web incrustada EOT', null],
  ['fon', 'font', 'font', 'Fuente de mapa de bits Windows', null],
  ['fnt', 'font', 'font', 'Archivo de fuente', null],
  ['bdf', 'font', 'font', 'Fuente de mapa de bits BDF', null],
  ['pcf', 'font', 'font', 'Fuente compilada PCF', null],
  ['pfb', 'font', 'font', 'Fuente PostScript Type 1', null],
  ['pfm', 'font', 'font', 'Métricas de fuente PostScript', null],
  ['afm', 'font', 'font', 'Métricas de fuente Adobe', 'text'],
  ['ttc', 'font', 'font', 'Colección de fuentes TrueType', null],
  ['otc', 'font', 'font', 'Colección de fuentes OpenType', null],
  ['sfd', 'font', 'font', 'Proyecto de fuente FontForge', null],

  // Executables & Installers
  ['exe', 'executable', 'executable', 'Aplicación ejecutable Windows', null],
  ['msi', 'executable', 'package', 'Instalador Windows MSI', null],
  ['msp', 'executable', 'package', 'Parche de instalador Windows', null],
  ['msu', 'executable', 'package', 'Actualización Windows MSU', null],
  ['com', 'executable', 'executable', 'Comando ejecutable DOS', null],
  ['scr', 'executable', 'executable', 'Protector de pantalla ejecutable', null],
  ['app', 'executable', 'executable', 'Aplicación macOS', null],
  ['pkg', 'executable', 'package', 'Paquete instalador PKG', null],
  ['mpkg', 'executable', 'package', 'Metapaquete instalador macOS', null],
  ['apk', 'executable', 'package', 'Paquete de aplicación APK', null],
  ['apks', 'executable', 'package', 'Conjunto de paquetes APK', null],
  ['xapk', 'executable', 'package', 'Paquete extendido XAPK', null],
  ['aab', 'executable', 'package', 'Paquete App Bundle (AAB)', null],
  ['ipa', 'executable', 'package', 'Aplicación iOS (IPA)', null],
  ['deb', 'executable', 'package', 'Paquete Debian/Ubuntu (DEB)', null],
  ['rpm', 'executable', 'package', 'Paquete Linux RPM', null],
  ['appimage', 'executable', 'executable', 'Aplicación portátil AppImage', null],
  ['flatpak', 'executable', 'package', 'Paquete Flatpak', null],
  ['flatpakref', 'executable', 'package', 'Referencia Flatpak', 'text'],
  ['snap', 'executable', 'package', 'Paquete Snap', null],
  ['run', 'executable', 'executable', 'Instalador ejecutable Linux', null],
  ['bin', 'executable', 'executable', 'Archivo binario', null],
  ['elf', 'executable', 'executable', 'Ejecutable binario ELF', null],
  ['out', 'executable', 'executable', 'Binario compilado', null],
  ['dll', 'executable', 'library', 'Biblioteca dinámica DLL', null],
  ['so', 'executable', 'library', 'Biblioteca compartida Linux', null],
  ['dylib', 'executable', 'library', 'Biblioteca dinámica macOS', null],
  ['lib', 'executable', 'library', 'Biblioteca estática', null],
  ['a', 'executable', 'library', 'Archivo de biblioteca estática', null],
  ['o', 'executable', 'library', 'Código objeto compilado', null],
  ['ocx', 'executable', 'library', 'Control ActiveX', null],

  // Disk Images & Virtual Machines
  ['iso', 'disk_image', 'disk_image', 'Imagen de disco ISO', null],
  ['img', 'disk_image', 'disk_image', 'Imagen de disco IMG', null],
  ['dmg', 'disk_image', 'disk_image', 'Imagen de disco macOS (DMG)', null],
  ['sparseimage', 'disk_image', 'disk_image', 'Imagen dispersa macOS', null],
  ['vhd', 'disk_image', 'disk_image', 'Disco duro virtual VHD', null],
  ['vhdx', 'disk_image', 'disk_image', 'Disco duro virtual VHDX', null],
  ['vmdk', 'disk_image', 'disk_image', 'Disco virtual VMware', null],
  ['vdi', 'disk_image', 'disk_image', 'Disco virtual VirtualBox', null],
  ['qcow', 'disk_image', 'disk_image', 'Imagen de disco QEMU', null],
  ['qcow2', 'disk_image', 'disk_image', 'Imagen de disco QEMU QCOW2', null],
  ['ova', 'disk_image', 'disk_image', 'Máquina virtual empaquetada OVA', null],
  ['ovf', 'disk_image', 'disk_image', 'Descriptor de máquina virtual OVF', 'text'],
  ['nrg', 'disk_image', 'disk_image', 'Imagen de disco Nero', null],
  ['ccd', 'disk_image', 'disk_image', 'Imagen CloneCD', null],
  ['cdi', 'disk_image', 'disk_image', 'Imagen DiscJuggler', null],
  ['toast', 'disk_image', 'disk_image', 'Imagen de disco Toast', null],
  ['wim', 'disk_image', 'disk_image', 'Imagen de sistema Windows WIM', null],
  ['esd', 'disk_image', 'disk_image', 'Imagen cifrada Windows ESD', null],
  ['ipsw', 'disk_image', 'disk_image', 'Firmware de dispositivo Apple', null],

  // Backups & Temporary
  ['bak', 'backup', 'backup', 'Copia de seguridad', null],
  ['backup', 'backup', 'backup', 'Copia de seguridad', null],
  ['old', 'backup', 'backup', 'Versión anterior / respaldo', null],
  ['orig', 'backup', 'backup', 'Archivo original de respaldo', null],
  ['tmp', 'backup', 'backup', 'Archivo temporal', null],
  ['temp', 'backup', 'backup', 'Archivo temporal', null],
  ['swp', 'backup', 'backup', 'Archivo de intercambio temporal', null],
  ['swo', 'backup', 'backup', 'Archivo temporal de editor', null],
  ['dmp', 'backup', 'backup', 'Volcado de memoria', null],
  ['dump', 'backup', 'backup', 'Volcado de datos', null],
  ['tib', 'backup', 'backup', 'Respaldo Acronis True Image', null],
  ['gho', 'backup', 'backup', 'Imagen de respaldo Ghost', null],
  ['bkf', 'backup', 'backup', 'Copia de seguridad Windows', null],

  // System & Configuration
  ['ini', 'system', 'code_config', 'Archivo de configuración INI', 'text'],
  ['cfg', 'system', 'code_config', 'Archivo de configuración', 'text'],
  ['conf', 'system', 'code_config', 'Archivo de configuración', 'text'],
  ['config', 'system', 'code_config', 'Archivo de configuración', 'text'],
  ['env', 'system', 'code_config', 'Variables de entorno', 'text'],
  ['properties', 'system', 'code_config', 'Propiedades de configuración', 'text'],
  ['props', 'system', 'code_xml', 'Propiedades de proyecto', 'text'],
  ['plist', 'system', 'code_config', 'Lista de propiedades (PLIST)', 'text'],
  ['editorconfig', 'system', 'code_config', 'Configuración EditorConfig', 'text'],
  ['gitignore', 'system', 'code_config', 'Reglas de exclusión Git', 'text'],
  ['gitattributes', 'system', 'code_config', 'Atributos Git', 'text'],
  ['dockerignore', 'system', 'container', 'Reglas de exclusión Docker', 'text'],
  ['npmrc', 'system', 'code_config', 'Configuración npm', 'text'],
  ['htaccess', 'system', 'code_config', 'Configuración de servidor Apache', 'text'],
  ['reg', 'system', 'system', 'Entrada de registro Windows', 'text'],
  ['inf', 'system', 'system', 'Información de controlador INF', 'text'],
  ['sys', 'system', 'system', 'Archivo de sistema', null],
  ['drv', 'system', 'system', 'Controlador de dispositivo', null],
  ['lnk', 'system', 'system', 'Acceso directo Windows', null],
  ['url', 'system', 'web_html', 'Acceso directo web', 'text'],
  ['desktop', 'system', 'system', 'Lanzador de escritorio Linux', 'text'],
  ['service', 'system', 'system', 'Unidad de servicio systemd', 'text'],
  ['kext', 'system', 'system', 'Extensión de núcleo macOS', null],

  // Security, Certificates & Keys
  ['pem', 'security', 'certificate', 'Certificado / Clave PEM', 'text'],
  ['crt', 'security', 'certificate', 'Certificado digital CRT', 'text'],
  ['cer', 'security', 'certificate', 'Certificado digital CER', null],
  ['der', 'security', 'certificate', 'Certificado binario DER', null],
  ['p7b', 'security', 'certificate', 'Paquete de certificados PKCS#7', null],
  ['p12', 'security', 'certificate', 'Contenedor de certificado PKCS#12', null],
  ['pfx', 'security', 'certificate', 'Certificado con clave privada PFX', null],
  ['jks', 'security', 'certificate', 'Almacén de claves Java', null],
  ['csr', 'security', 'certificate', 'Solicitud de certificado CSR', 'text'],
  ['crl', 'security', 'certificate', 'Lista de revocación de certificados', null],
  ['key', 'security', 'key_crypto', 'Clave criptográfica / Presentación', null],
  ['gpg', 'security', 'key_crypto', 'Archivo cifrado GPG', null],
  ['pgp', 'security', 'key_crypto', 'Archivo cifrado PGP', null],
  ['asc', 'security', 'key_crypto', 'Clave o firma ASCII Armored', 'text'],
  ['sig', 'security', 'key_crypto', 'Firma digital', null],
  ['age', 'security', 'key_crypto', 'Archivo cifrado Age', null],
  ['enc', 'security', 'key_crypto', 'Archivo cifrado', null],
  ['kdbx', 'security', 'key_crypto', 'Base de contraseñas KeePass', null],
  ['kdb', 'security', 'key_crypto', 'Base de contraseñas KeePass', null],
  ['ovpn', 'security', 'key_crypto', 'Perfil OpenVPN', 'text'],
  ['ppk', 'security', 'key_crypto', 'Clave privada PuTTY', 'text'],

  // Misc: Torrents, Games & ROMs
  ['torrent', 'misc', 'torrent', 'Archivo BitTorrent', null],
  ['magnet', 'misc', 'torrent', 'Enlace Magnet', 'text'],
  ['rom', 'misc', 'game', 'Imagen ROM de consola', null],
  ['nes', 'misc', 'game', 'ROM de NES', null],
  ['sfc', 'misc', 'game', 'ROM de Super Nintendo', null],
  ['smc', 'misc', 'game', 'ROM de Super Nintendo', null],
  ['gb', 'misc', 'game', 'ROM de Game Boy', null],
  ['gbc', 'misc', 'game', 'ROM de Game Boy Color', null],
  ['gba', 'misc', 'game', 'ROM de Game Boy Advance', null],
  ['nds', 'misc', 'game', 'ROM de Nintendo DS', null],
  ['n64', 'misc', 'game', 'ROM de Nintendo 64', null],
  ['z64', 'misc', 'game', 'ROM de Nintendo 64', null],
  ['nsp', 'misc', 'game', 'Paquete de juego NSP', null],
  ['xci', 'misc', 'game', 'Cartucho de juego XCI', null],
  ['wad', 'misc', 'game', 'Paquete de datos de juego WAD', null],
  ['pak', 'misc', 'game', 'Paquete de recursos de juego PAK', null],
  ['vpk', 'misc', 'game', 'Paquete Valve VPK', null],
  ['mcpack', 'misc', 'game', 'Paquete de recursos Minecraft', null],
  ['mcworld', 'misc', 'game', 'Mundo de Minecraft', null],
];

const EXACT_EN_LABELS: Record<string, string> = {
  'Documento de texto': 'Text document',
  'Documento de texto enriquecido': 'Rich text document',
  'Documento de Word': 'Word document',
  'Documento de Word con macros': 'Word macro-enabled document',
  'Plantilla de Word': 'Word template',
  'Documento de Pages': 'Pages document',
  'Documento de Works': 'Works document',
  'Acceso a documento': 'Document shortcut',
  'Bibliografía BibTeX': 'BibTeX bibliography',
  'Registro de eventos': 'Log file',
  'Archivo de información': 'Information file',
  'Archivo de notas': 'Notes file',
  'Mensaje de correo': 'Email message',
  'Correo electrónico': 'Email message',
  'Correo electrónico de Apple Mail': 'Apple Mail message',
  'Buzón de correo': 'Mailbox archive',
  'Plantilla de correo': 'Email template',
  'Página de manual': 'Manual page',
  'Archivo de nota': 'Note file',
  'Diseño de InDesign': 'InDesign layout',
  'Plantilla de InDesign': 'InDesign template',
  'Paquete de InDesign': 'InDesign package',
  'Documento de Publisher / Clave pública': 'Publisher document / Public key',
  'Archivo de impresión': 'Print file',
  'Imagen de documento Microsoft': 'Microsoft Document Imaging',
  'Hoja de cálculo Excel con macros': 'Excel macro-enabled spreadsheet',
  'Hoja de cálculo binaria Excel': 'Excel binary spreadsheet',
  'Plantilla de Excel': 'Excel template',
  'Plantilla de hoja de cálculo': 'Spreadsheet template',
  'Hoja de cálculo plana OpenDocument': 'Flat OpenDocument spreadsheet',
  'Valores separados por comas (CSV)': 'Comma-separated values (CSV)',
  'Valores separados por tabulaciones (TSV)': 'Tab-separated values (TSV)',
  'Tabla delimitada por barras': 'Pipe-delimited table',
  'Intercambio de datos de tabla': 'Data interchange format table',
  'Acceso a hoja de cálculo': 'Spreadsheet shortcut',
  'Presentación PowerPoint con macros': 'PowerPoint macro-enabled presentation',
  'Diapositivas PowerPoint': 'PowerPoint slideshow',
  'Plantilla de presentación': 'Presentation template',
  'Presentación plana OpenDocument': 'Flat OpenDocument presentation',
  'Acceso a presentación': 'Presentation shortcut',
  'Libro FictionBook comprimido': 'Compressed FictionBook eBook',
  'Documento escaneado DjVu': 'DjVu scanned document',
  'Base de datos / eBook Palm': 'Palm database / eBook',
  'Libro Apple Books': 'Apple Books eBook',
  'Licencia Adobe Digital Editions': 'Adobe Digital Editions license',
  'Metadatos de publicación EPUB': 'EPUB publication metadata',
  'Imagen PNG animada': 'Animated PNG image',
  'Imagen animada GIF': 'Animated GIF image',
  'Imagen mapa de bits BMP': 'BMP bitmap image',
  'Imagen mapa de bits DIB': 'DIB bitmap image',
  'Icono de aplicación ICO': 'ICO application icon',
  'Cursor de imagen': 'Image cursor',
  'Icono de macOS': 'macOS icon',
  'Textura DirectDraw': 'DirectDraw texture',
  'Documento grande Photoshop': 'Photoshop large document',
  'Imagen HDR OpenEXR': 'OpenEXR HDR image',
  'Imagen de alto rango dinámico': 'High dynamic range image',
  'Imagen escala de grises PGM': 'PGM grayscale image',
  'Imagen mapa de bits PBM': 'PBM bitmap image',
  'Mapa de bits XBM': 'XBM bitmap',
  'Mapa de píxeles XPM': 'XPM pixmap',
  'Imagen inalámbrica WBMP': 'WBMP wireless bitmap',
  'Gráfico vectorial SVG comprimido': 'Compressed SVG vector graphic',
  'Gráfico Corel Exchange': 'Corel Exchange graphic',
  'Metarchivo de Windows WMF': 'Windows Metafile (WMF)',
  'Metarchivo mejorado EMF': 'Enhanced Metafile (EMF)',
  'Dibujo plano OpenDocument': 'Flat OpenDocument drawing',
  'Imagen fotográfica RAW': 'Camera RAW photo',
  'Negativo digital DNG': 'DNG digital negative',
  'Biblioteca de materiales 3D': '3D material library',
  'Malla 3D STL': 'STL 3D mesh',
  'Modelo 3D binario GLB': 'GLB binary 3D model',
  'Escena 3D USD binaria': 'Binary USD 3D scene',
  'Paquete 3D AR USDZ': 'USDZ 3D AR package',
  'Nube de puntos / Malla PLY': 'PLY point cloud / mesh',
  'Geometría 3D OFF': 'OFF 3D geometry',
  'Modelo de impresión 3D 3MF': '3MF 3D printing model',
  'Modelo aditivo AMF': 'AMF additive manufacturing model',
  'Escena binaria Maya': 'Maya binary scene',
  'Objeto LightWave 3D': 'LightWave 3D object',
  'Caché 3D Alembic': 'Alembic 3D cache',
  'Escultura ZBrush': 'ZBrush sculpt',
  'Plano CAD AutoCAD DWG': 'AutoCAD DWG drawing',
  'Intercambio CAD DXF': 'DXF CAD exchange',
  'Diseño web CAD DWF': 'DWF CAD web design',
  'Modelo sólido ACIS': 'ACIS solid model',
  'Modelo BIM IFC': 'IFC BIM model',
  'Audio AIFF comprimido': 'Compressed AIFF audio',
  'Audiolibro M4B': 'M4B audiobook',
  'Tono de llamada M4R': 'M4R ringtone',
  'Secuencia MIDI': 'MIDI sequence',
  'Audio de voz AMR': 'AMR voice audio',
  'Audio AMR banda ancha': 'Wideband AMR audio',
  'Metarchivo RealAudio': 'RealAudio metafile',
  'Archivo de sonido': 'Sound file',
  'Audio DSD de alta resolución': 'High-resolution DSD audio',
  'Audio de voz Speex': 'Speex voice audio',
  'Módulo tracker XM': 'XM tracker module',
  'Banco de sonidos SoundFont': 'SoundFont sound bank',
  'Instrumento SFZ': 'SFZ instrument',
  'Hoja de pistas CUE': 'CUE sheet',
  'Flujo de video MPEG-2': 'MPEG-2 video stream',
  'Multimedia MPEG-2': 'MPEG-2 media',
  'Video móvil 3GP': '3GP mobile video',
  'Video móvil 3G2': '3G2 mobile video',
  'Información DVD (IFO)': 'DVD info (IFO)',
  'Video RealMedia variable': 'RealMedia variable bitrate video',
  'Animación Shockwave Flash': 'Shockwave Flash animation',
  'Video profesional MXF': 'MXF professional video',
  'Flujo de video H.264': 'H.264 video stream',
  'Flujo de video H.265': 'H.265 video stream',
  'Flujo de video HEVC': 'HEVC video stream',
  'Archivo TAR comprimido (TGZ)': 'Compressed TAR archive (TGZ)',
  'Archivo TAR.BZ2': 'TAR.BZ2 archive',
  'Archivo TAR.XZ': 'TAR.XZ archive',
  'Archivo comprimido Unix': 'Unix compressed archive',
  'Aplicación web Java (WAR)': 'Java web application (WAR)',
  'Aplicación empresarial Java': 'Java enterprise application',
  'Extensión de navegador XPI': 'XPI browser extension',
  'Extensión Chrome CRX': 'Chrome extension (CRX)',
  'Extensión Visual Studio': 'Visual Studio extension',
  'Datos JSON con comentarios': 'JSON with comments',
  'Líneas JSON (JSONL)': 'JSON Lines (JSONL)',
  'Registro HTTP HAR': 'HTTP Archive log (HAR)',
  'Hoja de estilo XSL': 'XSL stylesheet',
  'Transformación XSLT': 'XSLT transformation',
  'Definición de tipo DTD': 'DTD type definition',
  'Definición de servicio WSDL': 'WSDL service definition',
  'Script Python sin consola': 'Windowless Python script',
  'Definición de tipos Python': 'Python type stub',
  'Bytecode compilado Python': 'Compiled Python bytecode',
  'Cuaderno Jupyter': 'Jupyter notebook',
  'Sumas de verificación': 'Checksums file',
  'Script de compilación Gradle': 'Gradle build script',
  'Cabecera C/C++': 'C/C++ header',
  'Cabecera C++': 'C++ header',
  'Cabecera Erlang': 'Erlang header',
  'Tarea Rake': 'Rake task',
  'Código ensamblador': 'Assembly code',
  'Contrato Solidity': 'Solidity smart contract',
  'Shader de vértices': 'Vertex shader',
  'Shader de fragmentos': 'Fragment shader',
  'Script de shell': 'Shell script',
  'Script por lotes (BAT)': 'Batch script (BAT)',
  'Script de comandos Windows': 'Windows command script',
  'Archivo Dockerfile': 'Dockerfile',
  'Archivo Makefile': 'Makefile',
  'Reglas de compilación Make': 'Make build rules',
  'Archivo de compilación Ninja': 'Ninja build file',
  'Archivo Bazel': 'Bazel build file',
  'Extensión Starlark Bazel': 'Bazel Starlark extension',
  'Infraestructura Terraform': 'Terraform configuration',
  'Variables Terraform': 'Terraform variables',
  'Expresión Nix': 'Nix expression',
  'Esquema GraphQL': 'GraphQL schema',
  'Consulta GraphQL': 'GraphQL query',
  'Definición Protocol Buffers': 'Protocol Buffers definition',
  'Definición Apache Thrift': 'Apache Thrift definition',
  'Texto WebAssembly': 'WebAssembly text',
  'Diferencias de código (Diff)': 'Code diff',
  'Parche de código (Patch)': 'Code patch',
  'Mapa de código fuente': 'Source map',
  'Archivo de bloqueo de dependencias': 'Dependency lockfile',
  'Solución Visual Studio': 'Visual Studio solution',
  'Script de base de datos SQL': 'SQL database script',
  'Base de datos': 'Database',
  'Registro de transacciones SQL': 'SQL transaction log',
  'Datos columnares Parquet': 'Parquet columnar data',
  'Datos serializados Avro': 'Avro serialized data',
  'Datos columnares ORC': 'ORC columnar data',
  'Datos científicos HDF5': 'HDF5 scientific data',
  'Datos científicos NetCDF': 'NetCDF scientific data',
  'Objeto serializado R': 'R serialized object',
  'Conjunto de datos Stata': 'Stata dataset',
  'Tabla de base de datos DBF': 'DBF database table',
  'Archivo de datos': 'Data file',
  'Archivo de datos / partida': 'Data / save file',
  'Matriz NumPy': 'NumPy array',
  'Matrices NumPy comprimidas': 'Compressed NumPy arrays',
  'Objeto Python Pickle': 'Python Pickle object',
  'Modelo de IA ONNX': 'ONNX AI model',
  'Pesos de modelo Safetensors': 'Safetensors model weights',
  'Modelo cuantizado GGUF': 'GGUF quantized model',
  'Tarjeta de contacto vCard': 'vCard contact card',
  'Evento de calendario iCalendar': 'iCalendar event',
  'Calendario iCal': 'iCal calendar',
  'Evento vCalendar': 'vCalendar event',
  'Ruta GPS (GPX)': 'GPS track (GPX)',
  'Mapa Keyhole (KML)': 'Keyhole map (KML)',
  'Mapa KML comprimido': 'Compressed KML map',
  'Datos geográficos GeoJSON': 'GeoJSON geographic data',
  'Topología geográfica TopoJSON': 'TopoJSON geographic topology',
  'Capa cartográfica Shapefile': 'Shapefile map layer',
  'Teselas de mapa MBTiles': 'MBTiles map tiles',
  'Fuente web incrustada EOT': 'EOT embedded web font',
  'Fuente de mapa de bits Windows': 'Windows bitmap font',
  'Archivo de fuente': 'Font file',
  'Fuente de mapa de bits BDF': 'BDF bitmap font',
  'Fuente compilada PCF': 'PCF compiled font',
  'Métricas de fuente PostScript': 'PostScript font metrics',
  'Métricas de fuente Adobe': 'Adobe font metrics',
  'Colección de fuentes TrueType': 'TrueType font collection',
  'Colección de fuentes OpenType': 'OpenType font collection',
  'Proyecto de fuente FontForge': 'FontForge font project',
  'Aplicación ejecutable Windows': 'Windows executable',
  'Instalador Windows MSI': 'Windows MSI installer',
  'Parche de instalador Windows': 'Windows installer patch',
  'Actualización Windows MSU': 'Windows MSU update',
  'Comando ejecutable DOS': 'DOS executable command',
  'Protector de pantalla ejecutable': 'Executable screensaver',
  'Aplicación macOS': 'macOS application',
  'Paquete instalador PKG': 'PKG installer package',
  'Metapaquete instalador macOS': 'macOS installer metapackage',
  'Paquete de aplicación APK': 'APK application package',
  'Conjunto de paquetes APK': 'APK package set',
  'Paquete extendido XAPK': 'XAPK extended package',
  'Aplicación iOS (IPA)': 'iOS application (IPA)',
  'Aplicación portátil AppImage': 'AppImage portable application',
  'Referencia Flatpak': 'Flatpak reference',
  'Instalador ejecutable Linux': 'Linux executable installer',
  'Archivo binario': 'Binary file',
  'Ejecutable binario ELF': 'ELF binary executable',
  'Binario compilado': 'Compiled binary',
  'Biblioteca dinámica DLL': 'DLL dynamic library',
  'Biblioteca compartida Linux': 'Linux shared library',
  'Biblioteca dinámica macOS': 'macOS dynamic library',
  'Biblioteca estática': 'Static library',
  'Archivo de biblioteca estática': 'Static library archive',
  'Código objeto compilado': 'Compiled object code',
  'Control ActiveX': 'ActiveX control',
  'Imagen de disco macOS (DMG)': 'macOS disk image (DMG)',
  'Imagen dispersa macOS': 'macOS sparse image',
  'Disco duro virtual VHD': 'VHD virtual hard disk',
  'Disco duro virtual VHDX': 'VHDX virtual hard disk',
  'Disco virtual VMware': 'VMware virtual disk',
  'Disco virtual VirtualBox': 'VirtualBox virtual disk',
  'Máquina virtual empaquetada OVA': 'OVA virtual appliance',
  'Descriptor de máquina virtual OVF': 'OVF virtual machine descriptor',
  'Imagen de sistema Windows WIM': 'Windows WIM system image',
  'Imagen cifrada Windows ESD': 'Windows ESD encrypted image',
  'Firmware de dispositivo Apple': 'Apple device firmware',
  'Copia de seguridad': 'Backup file',
  'Copia de seguridad Windows': 'Windows backup',
  'Versión anterior / respaldo': 'Previous version / backup',
  'Archivo original de respaldo': 'Original backup file',
  'Archivo temporal': 'Temporary file',
  'Archivo de intercambio temporal': 'Temporary swap file',
  'Archivo temporal de editor': 'Temporary editor file',
  'Volcado de memoria': 'Memory dump',
  'Volcado de datos': 'Data dump',
  'Respaldo Acronis True Image': 'Acronis True Image backup',
  'Imagen de respaldo Ghost': 'Ghost backup image',
  'Archivo de configuración INI': 'INI configuration file',
  'Archivo de configuración': 'Configuration file',
  'Variables de entorno': 'Environment variables',
  'Propiedades de configuración': 'Configuration properties',
  'Propiedades de proyecto': 'Project properties',
  'Lista de propiedades (PLIST)': 'Property list (PLIST)',
  'Reglas de exclusión Git': 'Git ignore rules',
  'Atributos Git': 'Git attributes',
  'Reglas de exclusión Docker': 'Docker ignore rules',
  'Configuración de servidor Apache': 'Apache server configuration',
  'Entrada de registro Windows': 'Windows registry entry',
  'Información de controlador INF': 'INF driver information',
  'Archivo de sistema': 'System file',
  'Controlador de dispositivo': 'Device driver',
  'Acceso directo Windows': 'Windows shortcut',
  'Acceso directo web': 'Web shortcut',
  'Lanzador de escritorio Linux': 'Linux desktop launcher',
  'Unidad de servicio systemd': 'systemd service unit',
  'Extensión de núcleo macOS': 'macOS kernel extension',
  'Certificado / Clave PEM': 'PEM certificate / key',
  'Certificado digital CRT': 'CRT digital certificate',
  'Certificado digital CER': 'CER digital certificate',
  'Certificado binario DER': 'DER binary certificate',
  'Paquete de certificados PKCS#7': 'PKCS#7 certificate bundle',
  'Contenedor de certificado PKCS#12': 'PKCS#12 certificate container',
  'Certificado con clave privada PFX': 'PFX certificate with private key',
  'Almacén de claves Java': 'Java keystore',
  'Solicitud de certificado CSR': 'CSR certificate signing request',
  'Lista de revocación de certificados': 'Certificate revocation list',
  'Clave criptográfica / Presentación': 'Cryptographic key / Presentation',
  'Archivo cifrado GPG': 'GPG encrypted file',
  'Archivo cifrado PGP': 'PGP encrypted file',
  'Clave o firma ASCII Armored': 'ASCII Armored key or signature',
  'Firma digital': 'Digital signature',
  'Archivo cifrado Age': 'Age encrypted file',
  'Archivo cifrado': 'Encrypted file',
  'Base de contraseñas KeePass': 'KeePass password database',
  'Perfil OpenVPN': 'OpenVPN profile',
  'Clave privada PuTTY': 'PuTTY private key',
  'Archivo BitTorrent': 'BitTorrent file',
  'Enlace Magnet': 'Magnet link',
  'Imagen ROM de consola': 'Console ROM image',
  'Paquete de juego NSP': 'NSP game package',
  'Cartucho de juego XCI': 'XCI game cartridge',
  'Paquete de datos de juego WAD': 'WAD game data package',
  'Paquete de recursos de juego PAK': 'PAK game resource package',
  'Paquete Valve VPK': 'Valve VPK package',
  'Paquete de recursos Minecraft': 'Minecraft resource pack',
  'Mundo de Minecraft': 'Minecraft world',
  'Archivo desconocido': 'Unknown file',
};

const PREFIX_EN_RULES: ReadonlyArray<[prefix: string, format: (rest: string) => string]> = [
  ['Documento ', (rest) => `${rest} document`],
  ['Plantilla ', (rest) => `${rest} template`],
  ['Guion ', (rest) => `${rest} script`],
  ['Esquema ', (rest) => `${rest} schema`],
  ['Hoja de cálculo ', (rest) => `${rest} spreadsheet`],
  ['Hoja de estilos ', (rest) => `${rest} stylesheet`],
  ['Presentación ', (rest) => `${rest} presentation`],
  ['Libro electrónico ', (rest) => `${rest} eBook`],
  ['Cómic comprimido ', (rest) => `${rest} comic archive`],
  ['Gráfico vectorial ', (rest) => `${rest} vector graphic`],
  ['Ilustración ', (rest) => `${rest} illustration`],
  ['Lienzo ', (rest) => `${rest} canvas`],
  ['Dibujo ', (rest) => `${rest} drawing`],
  ['Diseño ', (rest) => `${rest} design`],
  ['Diagrama ', (rest) => `${rest} diagram`],
  ['Imagen de disco ', (rest) => `${rest} disk image`],
  ['Imagen ', (rest) => `${rest} image`],
  ['Modelo 3D ', (rest) => `${rest} 3D model`],
  ['Modelo CAD ', (rest) => `${rest} CAD model`],
  ['Modelo ', (rest) => `${rest} model`],
  ['Escena 3D ', (rest) => `${rest} 3D scene`],
  ['Escena ', (rest) => `${rest} scene`],
  ['Proyecto 3D ', (rest) => `${rest} 3D project`],
  ['Proyecto ', (rest) => `${rest} project`],
  ['Gráfico 3D ', (rest) => `${rest} 3D graphic`],
  ['Mundo 3D ', (rest) => `${rest} 3D world`],
  ['Pieza ', (rest) => `${rest} part`],
  ['Ensamblaje ', (rest) => `${rest} assembly`],
  ['Script CAD ', (rest) => `${rest} CAD script`],
  ['Audio sin pérdida ', (rest) => `${rest} lossless audio`],
  ['Audio ', (rest) => `${rest} audio`],
  ['Lista de reproducción ', (rest) => `${rest} playlist`],
  ['Video ', (rest) => `${rest} video`],
  ['Subtítulos ', (rest) => `${rest} subtitles`],
  ['Archivo comprimido ', (rest) => `${rest} archive`],
  ['Archivo empaquetado ', (rest) => `${rest} archive`],
  ['Archivo web ', (rest) => `${rest} web archive`],
  ['Paquete ', (rest) => `${rest} package`],
  ['Código ', (rest) => `${rest} code`],
  ['Módulo ', (rest) => `${rest} module`],
  ['Componente ', (rest) => `${rest} component`],
  ['Datos ', (rest) => `${rest} data`],
  ['Configuración ', (rest) => `${rest} configuration`],
  ['Canal ', (rest) => `${rest} feed`],
  ['Script ', (rest) => `${rest} script`],
  ['Manifiesto ', (rest) => `${rest} manifest`],
  ['Página ', (rest) => `${rest} page`],
  ['Base de datos ', (rest) => `${rest} database`],
  ['Fuente web ', (rest) => `${rest} web font`],
  ['Fuente ', (rest) => `${rest} font`],
  ['ROM de ', (rest) => `${rest} ROM`],
  ['Shader ', (rest) => `${rest} shader`],
  ['Bytecode ', (rest) => `${rest} bytecode`],
  ['Sprite ', (rest) => `${rest} sprite`],
  ['Karaoke ', (rest) => `${rest} karaoke`],
];

function translateLabelToEn(labelEs: string): string {
  const exact = EXACT_EN_LABELS[labelEs];
  if (exact) return exact;
  for (const [prefix, format] of PREFIX_EN_RULES) {
    if (labelEs.startsWith(prefix)) {
      return format(labelEs.slice(prefix.length));
    }
  }
  return labelEs;
}

export const FILE_TYPE_CATALOG: ReadonlyMap<string, FileTypeEntry> = new Map(
  RAW_CATALOG.map(([ext, category, glyphId, labelEs, nativePreviewKind = null]) => [
    ext,
    {
      ext,
      category,
      glyphId,
      labelEs,
      labelEn: translateLabelToEn(labelEs),
      nativePreviewKind,
    },
  ])
);

export const UNKNOWN_FILE_TYPE: FileTypeEntry = {
  ext: '',
  category: 'unknown',
  glyphId: 'unknown',
  labelEs: 'Archivo desconocido',
  labelEn: 'Unknown file',
  nativePreviewKind: null,
};

const SAFE_NATIVE_IMAGE_MIMES = new Set([
  'image/jpeg',
  'image/jpg',
  'image/png',
  'image/gif',
  'image/webp',
  'image/avif',
  'image/bmp',
  'image/x-icon',
  'image/vnd.microsoft.icon',
]);

const SAFE_NATIVE_VIDEO_MIMES = new Set([
  'video/mp4',
  'video/webm',
  'video/ogg',
  'video/quicktime',
  'video/x-m4v',
]);

const SAFE_NATIVE_AUDIO_MIMES = new Set([
  'audio/mpeg',
  'audio/mp3',
  'audio/wav',
  'audio/wave',
  'audio/x-wav',
  'audio/ogg',
  'audio/mp4',
  'audio/x-m4a',
  'audio/aac',
  'audio/flac',
  'audio/x-flac',
  'audio/opus',
]);

const SAFE_NATIVE_FONT_MIMES = new Set([
  'font/woff',
  'font/woff2',
  'font/ttf',
  'font/otf',
  'application/font-woff',
  'application/font-woff2',
  'application/x-font-ttf',
  'application/x-font-otf',
]);

const SAFE_NATIVE_TEXT_MIMES = new Set([
  'application/json',
  'application/ld+json',
  'application/xml',
  'application/xhtml+xml',
  'application/javascript',
  'application/x-javascript',
  'application/typescript',
  'application/x-yaml',
  'application/yaml',
  'application/toml',
  'application/x-sh',
  'application/sql',
]);

/**
 * Extracts a lowercase extension without the leading dot from a filename.
 * Returns empty string for filenames without an extension (e.g. "archivo_raro", "README").
 * Handles dotfiles such as ".env" or ".gitignore" as their dotfile extension.
 */
export function extractExtension(filename: string | null | undefined): string {
  if (!filename) return '';
  const trimmed = filename.trim();
  if (!trimmed) return '';
  const base = trimmed.split(/[/\\]/).pop() ?? trimmed;
  const lastDot = base.lastIndexOf('.');
  if (lastDot < 0) return '';
  if (lastDot === base.length - 1) return '';
  return base.slice(lastDot + 1).toLowerCase();
}

function normalizeExtOrFilename(input: string | null | undefined): string {
  if (!input) return '';
  const trimmed = input.trim();
  if (!trimmed) return '';
  if (trimmed.includes('.')) {
    return extractExtension(trimmed);
  }
  if (!trimmed.includes('/') && !trimmed.includes('\\')) {
    const candidate = trimmed.toLowerCase();
    if (FILE_TYPE_CATALOG.has(candidate)) {
      return candidate;
    }
  }
  return '';
}

function normalizeMime(mime?: string | null): string {
  if (!mime) return '';
  return mime.split(';')[0].trim().toLowerCase();
}

export interface FileTypeLookupResult {
  entry: FileTypeEntry;
  ext: string;
  isUnknown: boolean;
  badgeText: string;
}

/**
 * Resolves a filename (and optional MIME type) against the FileInfo-based catalog.
 * Unknown or missing extensions resolve to UNKNOWN_FILE_TYPE with isUnknown=true.
 */
export function lookupFileType(filename: string, mimeType?: string | null): FileTypeLookupResult {
  const ext = extractExtension(filename);
  const mime = normalizeMime(mimeType);

  if (ext) {
    // Disambiguate shared extensions using MIME when available
    if (ext === 'ts' && mime === 'video/mp2t') {
      return {
        entry: {
          ext: 'ts',
          category: 'video',
          glyphId: 'video',
          labelEs: 'Video MPEG-TS',
          labelEn: 'MPEG-TS video',
          nativePreviewKind: null,
        },
        ext: 'ts',
        isUnknown: false,
        badgeText: 'TS',
      };
    }

    if (ext === 'key' && mime.includes('keynote')) {
      return {
        entry: {
          ext: 'key',
          category: 'presentation',
          glyphId: 'presentation',
          labelEs: 'Presentación Keynote',
          labelEn: 'Keynote presentation',
          nativePreviewKind: null,
        },
        ext: 'key',
        isUnknown: false,
        badgeText: 'KEY',
      };
    }

    const found = FILE_TYPE_CATALOG.get(ext);
    if (found) {
      return {
        entry: found,
        ext,
        isUnknown: false,
        badgeText: ext.toUpperCase().slice(0, 5),
      };
    }
  }

  return {
    entry: {
      ...UNKNOWN_FILE_TYPE,
      ext,
    },
    ext,
    isUnknown: true,
    badgeText: '?',
  };
}

/**
 * Returns a human-friendly localized type description for FileInfoPanel and metadata views.
 * Defaults to Spanish ('es') for backward compatibility.
 */
export function getHumanFileTypeLabel(
  filename: string,
  mimeType?: string | null,
  isPlainText?: boolean,
  lang: 'es' | 'en' = 'es'
): string {
  const { entry, ext, isUnknown } = lookupFileType(filename, mimeType);
  if (!isUnknown) {
    return lang === 'en' ? entry.labelEn : entry.labelEs;
  }
  if (isPlainText) {
    return lang === 'en' ? 'Text document' : 'Documento de texto';
  }
  if (lang === 'en') {
    return ext ? `.${ext.toUpperCase()} file` : UNKNOWN_FILE_TYPE.labelEn;
  }
  return ext ? `Archivo .${ext.toUpperCase()}` : UNKNOWN_FILE_TYPE.labelEs;
}

/**
 * Deterministic central map of browser-native preview capabilities.
 * Accepts a bare extension ("pdf", ".pdf") or full filename ("doc.pdf"), optional MIME type,
 * and optional backend is_plain_text flag.
 */
export function getNativePreviewKind(
  extOrFilename: string | null | undefined,
  mime?: string | null,
  isPlainText?: boolean
): NativePreviewKind {
  const normalizedMime = normalizeMime(mime);
  const ext = normalizeExtOrFilename(extOrFilename);

  if (ext === 'svg' || normalizedMime === 'image/svg+xml') {
    return 'svg';
  }

  if (isPlainText === true) {
    return 'text';
  }

  if (ext) {
    if (ext === 'ts' && normalizedMime === 'video/mp2t') {
      return null;
    }
    const found = FILE_TYPE_CATALOG.get(ext);
    if (found) {
      return found.nativePreviewKind;
    }
  }

  if (normalizedMime) {
    if (normalizedMime === 'image/svg+xml') return 'svg';
    if (SAFE_NATIVE_IMAGE_MIMES.has(normalizedMime)) return 'image';
    if (SAFE_NATIVE_VIDEO_MIMES.has(normalizedMime)) return 'video';
    if (SAFE_NATIVE_AUDIO_MIMES.has(normalizedMime)) return 'audio';
    if (normalizedMime === 'application/pdf') return 'pdf';
    if (normalizedMime === 'application/zip' || normalizedMime === 'application/x-zip-compressed') return 'zip';
    if (SAFE_NATIVE_FONT_MIMES.has(normalizedMime)) return 'font';
    if (normalizedMime.startsWith('text/') || SAFE_NATIVE_TEXT_MIMES.has(normalizedMime)) return 'text';
  }

  return null;
}
