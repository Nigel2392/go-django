const path = require('path');

const tsLoaderConfig = {
    test: /\.ts$/i,
    use: 'ts-loader',
    exclude: '/node_modules/'
}

const tsxLoaderConfig = {
    test: /\.tsx$/i,
    use: 'ts-loader',
    exclude: '/node_modules/'
}

const cssLoaderConfig = {
    test: /\.css$/i,
    use: [
        'style-loader',
        'css-loader',
    ],
    exclude: '/node_modules/'
}

function baseConfig(rules = []) {
    if (rules.length === 0) {
        rules = [tsLoaderConfig, tsxLoaderConfig]
    }
    return {
        resolve: {
            extensions: ['.ts', '.tsx', '.css', '...'],
        },
        mode: 'production',
        module: {
            rules: [
                ...rules
            ]
        }
    }
}

module.exports = [
    {
        entry: './src/forms/assets_static_src/widgets/index.ts',
        output: {
            'path': path.resolve(__dirname, 'src/forms/assets/static/forms/js/'),
            'filename': 'index.js'
        },
        ...baseConfig([
            {
                test: /\.css$/i,
                use: [
                    'style-loader',
                    'css-loader',
                ]
            },
            {
                test: /\.ts$/i,
                use: [
                    "ts-loader",
                ]
            }
        ]),
    },
    {
        entry: './contrib/editor/features/images/static_src/image.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/editor/features/images/static/images/editorjs/'),
            'filename': 'image.js'
        },
        ...baseConfig([
            tsLoaderConfig, tsxLoaderConfig,
        ]),
    },
    {
        entry: './contrib/editor/features/images/static_src/images.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/editor/features/images/static/images/editorjs/'),
            'filename': 'images.js'
        },
        ...baseConfig([
            tsLoaderConfig, tsxLoaderConfig,
        ]),
    },
    {
        entry: './contrib/admin/chooser/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/admin/chooser/assets/static/chooser/js/'),
            'filename': 'index.js'
        },
        ...baseConfig(),
    },
    {
        entry: './contrib/admin/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/admin/assets/static/admin/js/'),
            'filename': 'index.js'
        },
        ...baseConfig([
            {
                test: /\.css$/i,
                use: [
                    'style-loader',
                    'css-loader',
                ]
            },
            {
                test: /\.ts$/i,
                use: [
                    "ts-loader",
                ]
            }
        ]),
    },
    {
        name: 'admin2',
        entry: './contrib/admin2/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/admin2/assets/static/admin2/js/'),
            'filename': 'index.js'
        },
        ...baseConfig([
            {
                test: /\.css$/i,
                use: [
                    'style-loader',
                    'css-loader',
                ]
            },
            {
                test: /\.ts$/i,
                use: [
                    "ts-loader",
                ]
            }
        ]),
    },
    {
        entry: './contrib/pages/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/pages/assets/static/pages/admin/js/'),
            'filename': 'index.js'
        },
        ...baseConfig(),
    },
    {
        entry: './contrib/blocks/assets/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/blocks/assets/static/blocks/js/'),
            'filename': 'index.js'
        },
        ...baseConfig(),
    },
    {
        entry: './contrib/shop/assets/static_src/admin/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/shop/assets/static/shop/admin/js/'),
            'filename': 'coupon-generator.js'
        },
        ...baseConfig(),
    },
    {
        name: 'shop-public',
        entry: './contrib/shop/assets/static_src/public/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/shop/assets/static/shop/public/js/'),
            'filename': 'index.js'
        },
        ...baseConfig(),
    },
    {
        entry: './contrib/editor/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/editor/static/editorjs/js/'),
            'filename': 'index.js'
        },
        ...baseConfig(),
    },
    {
        entry: './contrib/editor/features/links/static_src/index.ts',
        output: {
            'path': path.resolve(__dirname, 'contrib/editor/features/links/static/links/editorjs/'),
            'filename': 'index.js'
        },
        ...baseConfig([
            tsLoaderConfig,
            tsxLoaderConfig,
            cssLoaderConfig
        ]),
    },
]
